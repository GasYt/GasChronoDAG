// Package atrace 实现 ChronoDAG 原生二进制时空胶囊归档协议（.atrace 格式 v1）。
//
// 物理字节布局（Big-Endian）：
//   - [0..5)   Magic Header: "CDAG\x01" (5 bytes)
//   - [5]      Flags: bit0=1 表示 Manifest 与 Blob Pool 启用确定性 gzip 压缩 (1 byte)
//   - [6..8)   Reserved: 0x0000 (2 bytes, 凑齐 8 字节头部对齐)
//   - [8..12)  ManifestLen: uint32 压缩后规范 JSON Manifest 字节数
//   - [...]    ManifestPayload: 剥离 Blobs 后的规范有序 JSON Manifest
//   - [...]    BlobCount: uint32 去重后按 SHA-256 字典序排列的 Blob 数量
//   - [...]    Repeated Blob Entries:
//                * HashRaw [32]byte (二进制 SHA-256 摘要)
//                * RawSize uint32   (解压后原始字节数)
//                * CompSize uint32  (压缩后载荷字节数)
//                * Payload []byte   (gzip 压缩或原始字节)
//   - [tail]   ArchiveChecksum [32]byte: 覆盖从偏移 0 到最后一个 Blob 末尾的整包 SHA-256 校验和
package atrace

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/chronodag/chronodag/internal/cas"
	"github.com/chronodag/chronodag/pkg/schema"
)

const (
	// MagicV1 是 .atrace v1 文件的 5 字节固定魔数签名。
	MagicV1 = "CDAG\x01"

	flagCompressed byte = 0x01

	// 安全防护阈值，防止畸形输入触发内存分配炸弹。
	maxManifestBytes   = 128 * 1024 * 1024 // 128 MiB
	maxSingleBlobBytes = 256 * 1024 * 1024 // 256 MiB
	maxBlobCount       = 1_000_000
)

var (
	ErrInvalidMagic     = errors.New("atrace: invalid magic header (expected CDAG\\x01)")
	ErrTruncatedArchive = errors.New("atrace: truncated or malformed archive")
	ErrChecksumMismatch = errors.New("atrace: archive sha256 checksum mismatch")
	ErrBlobIntegrity    = errors.New("atrace: blob sha256 or size integrity mismatch")
	ErrNilCapsule       = errors.New("atrace: cannot encode nil capsule")
)

func compressDeterministic(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	// 固定头部字段确保跨平台确定性字节输出
	zw.ModTime = time.Unix(0, 0).UTC()
	zw.OS = 255
	if _, err := zw.Write(raw); err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func decompressBounded(comp []byte, maxBytes int64) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(comp))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	lr := io.LimitReader(zr, maxBytes+1)
	out, err := io.ReadAll(lr)
	if err != nil {
		return nil, err
	}
	if int64(len(out)) > maxBytes {
		return nil, fmt.Errorf("atrace: decompressed payload exceeds limit (%d bytes)", maxBytes)
	}
	return out, nil
}

// Encode 将内存中的 Capsule 编码为带去重压缩 Blob 池与整包 SHA-256 校验和的 .atrace 字节流。
func Encode(c *schema.Capsule) ([]byte, error) {
	if c == nil {
		return nil, ErrNilCapsule
	}

	// 1. 构造剥离二进制 Blobs 后的规范 Manifest 副本（encoding/json 自动按字典序排序所有 map key）
	manifestCopy := *c
	if manifestCopy.Version == "" {
		manifestCopy.Version = schema.CapsuleVersionV1
	}
	manifestCopy.Blobs = nil

	manifestJSON, err := json.Marshal(&manifestCopy)
	if err != nil {
		return nil, fmt.Errorf("atrace: marshal manifest: %w", err)
	}
	compManifest, err := compressDeterministic(manifestJSON)
	if err != nil {
		return nil, fmt.Errorf("atrace: compress manifest: %w", err)
	}

	// 2. 规范化并去重 Blob 池（若传入 map key 非真实内容哈希则自动按真实 SHA-256 校验，若不一致报错以防静默损坏）
	type blobRecord struct {
		hashHex string
		hashRaw [32]byte
		raw     []byte
		comp    []byte
	}
	dedup := make(map[string][]byte, len(c.Blobs))
	for k, raw := range c.Blobs {
		actualHash := cas.HashBytes(raw)
		normKey := strings.ToLower(strings.TrimSpace(k))
		if normKey != "" && normKey != actualHash {
			return nil, fmt.Errorf("%w: blob key %s != content sha256 %s", ErrBlobIntegrity, normKey, actualHash)
		}
		dedup[actualHash] = raw
	}

	keys := make([]string, 0, len(dedup))
	for k := range dedup {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	records := make([]blobRecord, 0, len(keys))
	for _, k := range keys {
		raw := dedup[k]
		var hBytes [32]byte
		decodedHex, err := hex.DecodeString(k)
		if err != nil || len(decodedHex) != 32 {
			return nil, fmt.Errorf("%w: invalid sha256 hex %s", ErrBlobIntegrity, k)
		}
		copy(hBytes[:], decodedHex)

		comp, err := compressDeterministic(raw)
		if err != nil {
			return nil, fmt.Errorf("atrace: compress blob %s: %w", k, err)
		}
		records = append(records, blobRecord{
			hashHex: k,
			hashRaw: hBytes,
			raw:     raw,
			comp:    comp,
		})
	}

	// 3. 按二进制规范拼装帧并计算整包 SHA-256 Trailer
	var body bytes.Buffer
	body.WriteString(MagicV1)              // 5 bytes
	body.WriteByte(flagCompressed)         // 1 byte
	body.Write([]byte{0x00, 0x00})         // 2 bytes reserved

	var u32 [4]byte
	binary.BigEndian.PutUint32(u32[:], uint32(len(compManifest)))
	body.Write(u32[:])
	body.Write(compManifest)

	binary.BigEndian.PutUint32(u32[:], uint32(len(records)))
	body.Write(u32[:])

	for _, rec := range records {
		body.Write(rec.hashRaw[:])
		binary.BigEndian.PutUint32(u32[:], uint32(len(rec.raw)))
		body.Write(u32[:])
		binary.BigEndian.PutUint32(u32[:], uint32(len(rec.comp)))
		body.Write(u32[:])
		body.Write(rec.comp)
	}

	checksum := sha256.Sum256(body.Bytes())
	body.Write(checksum[:])
	return body.Bytes(), nil
}

// Decode 解析 .atrace 二进制字节流，严格验证魔数、整包 SHA-256 校验和及每个 Blob 的哈希完整性。
func Decode(data []byte) (*schema.Capsule, error) {
	// 最小合法长度：8(header) + 4(manifestLen) + 4(blobCount) + 32(checksum) = 48 bytes
	if len(data) < 48 {
		return nil, fmt.Errorf("%w: length=%d", ErrTruncatedArchive, len(data))
	}
	if string(data[:5]) != MagicV1 {
		return nil, ErrInvalidMagic
	}

	// 1. 首先校验尾部 32 字节整包 SHA-256 校验和
	payloadEnd := len(data) - 32
	expectedSum := data[payloadEnd:]
	actualSum := sha256.Sum256(data[:payloadEnd])
	if !bytes.Equal(expectedSum, actualSum[:]) {
		return nil, ErrChecksumMismatch
	}

	flags := data[5]
	isCompressed := (flags & flagCompressed) != 0
	offset := 8

	readU32 := func() (uint32, error) {
		if offset+4 > payloadEnd {
			return 0, ErrTruncatedArchive
		}
		v := binary.BigEndian.Uint32(data[offset : offset+4])
		offset += 4
		return v, nil
	}

	// 2. 读取并解码 Manifest JSON
	manifestLen, err := readU32()
	if err != nil {
		return nil, err
	}
	if manifestLen > maxManifestBytes || offset+int(manifestLen) > payloadEnd {
		return nil, fmt.Errorf("%w: invalid manifest length %d", ErrTruncatedArchive, manifestLen)
	}
	manifestFrame := data[offset : offset+int(manifestLen)]
	offset += int(manifestLen)

	var manifestJSON []byte
	if isCompressed {
		manifestJSON, err = decompressBounded(manifestFrame, maxManifestBytes)
		if err != nil {
			return nil, fmt.Errorf("atrace: decompress manifest: %w", err)
		}
	} else {
		manifestJSON = manifestFrame
	}

	var capsule schema.Capsule
	if err := json.Unmarshal(manifestJSON, &capsule); err != nil {
		return nil, fmt.Errorf("atrace: unmarshal manifest json: %w", err)
	}
	if capsule.Branches == nil {
		capsule.Branches = make(map[string]*schema.Branch)
	}
	if capsule.Nodes == nil {
		capsule.Nodes = make(map[string]*schema.ExecutionNode)
	}

	// 3. 读取并逐一验证去重 Blob Pool
	blobCount, err := readU32()
	if err != nil {
		return nil, err
	}
	if blobCount > maxBlobCount {
		return nil, fmt.Errorf("%w: blob count %d exceeds limit", ErrTruncatedArchive, blobCount)
	}

	blobs := make(map[string][]byte, blobCount)
	for i := uint32(0); i < blobCount; i++ {
		if offset+32 > payloadEnd {
			return nil, ErrTruncatedArchive
		}
		hashRaw := data[offset : offset+32]
		hashHex := hex.EncodeToString(hashRaw)
		offset += 32

		rawSize, err := readU32()
		if err != nil {
			return nil, err
		}
		compSize, err := readU32()
		if err != nil {
			return nil, err
		}
		if rawSize > maxSingleBlobBytes || compSize > maxSingleBlobBytes || offset+int(compSize) > payloadEnd {
			return nil, fmt.Errorf("%w: blob %s size out of bounds", ErrTruncatedArchive, hashHex)
		}
		blobFrame := data[offset : offset+int(compSize)]
		offset += int(compSize)

		var raw []byte
		if isCompressed {
			raw, err = decompressBounded(blobFrame, int64(rawSize)+1)
			if err != nil {
				return nil, fmt.Errorf("atrace: decompress blob %s: %w", hashHex, err)
			}
		} else {
			raw = make([]byte, len(blobFrame))
			copy(raw, blobFrame)
		}

		if uint32(len(raw)) != rawSize {
			return nil, fmt.Errorf("%w: blob %s declared %d bytes, got %d", ErrBlobIntegrity, hashHex, rawSize, len(raw))
		}
		verifySum := sha256.Sum256(raw)
		if !bytes.Equal(verifySum[:], hashRaw) {
			return nil, fmt.Errorf("%w: blob %s content sha256 mismatch", ErrBlobIntegrity, hashHex)
		}
		blobs[hashHex] = raw
	}

	if offset != payloadEnd {
		return nil, fmt.Errorf("%w: trailing unconsumed bytes (%d != %d)", ErrTruncatedArchive, offset, payloadEnd)
	}

	capsule.Blobs = blobs
	return &capsule, nil
}

// EncodeTo 将胶囊编码后写入任意 io.Writer。
func EncodeTo(w io.Writer, c *schema.Capsule) error {
	raw, err := Encode(c)
	if err != nil {
		return err
	}
	_, err = w.Write(raw)
	return err
}

// DecodeFrom 从任意 io.Reader 读取完整流并解码为 Capsule。
func DecodeFrom(r io.Reader) (*schema.Capsule, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return Decode(raw)
}

// SaveFile 将 Capsule 原子编码并保存为磁盘上的 .atrace 文件（自动创建缺失父目录）。
func SaveFile(path string, c *schema.Capsule) error {
	encoded, err := Encode(c)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("atrace: mkdir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".atrace-tmp-*")
	if err != nil {
		return fmt.Errorf("atrace: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(encoded); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("atrace: write temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("atrace: close temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(path)
		if err2 := os.Rename(tmpName, path); err2 != nil {
			_ = os.Remove(tmpName)
			return fmt.Errorf("atrace: commit file %s: %w", path, err2)
		}
	}
	return nil
}

// LoadFile 从本地磁盘路径加载并校验 .atrace 归档文件。
func LoadFile(path string) (*schema.Capsule, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("atrace: read file %s: %w", path, err)
	}
	return Decode(data)
}
