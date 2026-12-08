// Package cas 提供基于 SHA-256 的内容寻址对象存储（Content-Addressable Storage），
// 支持纯内存模式（适用于 WASM 与高速缓存）与分片磁盘模式（适用于本地工作区），
// 内置可选 gzip 透明压缩与读取时端到端 SHA-256 完整性校验。
package cas

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrNotFound 表示请求的对象哈希在存储中不存在。
	ErrNotFound = errors.New("cas: object not found")
	// ErrIntegrityMismatch 表示读取并解压后的内容 SHA-256 与寻址哈希不一致（数据损坏或被篡改）。
	ErrIntegrityMismatch = errors.New("cas: sha256 integrity verification failed")
	// ErrInvalidHash 表示传入的哈希格式非法。
	ErrInvalidHash = errors.New("cas: invalid sha256 hex hash")
)

// Stats 汇总对象存储的去重容量与物理压缩统计指标。
type Stats struct {
	ObjectCount   int   `json:"objectCount"`
	LogicalBytes  int64 `json:"logicalBytes"`
	PhysicalBytes int64 `json:"physicalBytes"`
}

// Store 定义内存与磁盘双模统一的并发安全内容寻址存储接口。
type Store interface {
	Put(data []byte) (string, error)
	Get(hash string) ([]byte, error)
	Has(hash string) bool
	Delete(hash string) error
	Hashes() ([]string, error)
	ExportBlobs() (map[string][]byte, error)
	ImportBlobs(blobs map[string][]byte) error
	Stats() Stats
}

// HashBytes 计算任意字节切片的标准 64 位小写十六进制 SHA-256 摘要。
func HashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ValidateHash 校验字符串是否为合法的 64 位十六进制 SHA-256 哈希。
func ValidateHash(hash string) error {
	if len(hash) != 64 {
		return fmt.Errorf("%w: length=%d", ErrInvalidHash, len(hash))
	}
	for i := 0; i < len(hash); i++ {
		c := hash[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return fmt.Errorf("%w: invalid char %q", ErrInvalidHash, c)
		}
	}
	return nil
}

func normalizeHash(hash string) (string, error) {
	if err := ValidateHash(hash); err != nil {
		return "", err
	}
	return strings.ToLower(hash), nil
}

func compressGzip(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(data); err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func decompressGzip(payload []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(zr)
}

func verifyHash(expectedHash string, raw []byte) error {
	actual := HashBytes(raw)
	if actual != expectedHash {
		return fmt.Errorf("%w: expected %s, got %s", ErrIntegrityMismatch, expectedHash, actual)
	}
	return nil
}

type memEntry struct {
	payload      []byte
	compressed   bool
	logicalBytes int
}

// MemoryStore 实现线程安全的内存内容寻址存储，支持可选透明 gzip 压缩。
type MemoryStore struct {
	mu       sync.RWMutex
	compress bool
	entries  map[string]memEntry
}

// NewMemoryStore 创建一个内存 CAS 实例。当 compress 为 true 时内部以 gzip 压缩形式驻留。
func NewMemoryStore(compress bool) *MemoryStore {
	return &MemoryStore{
		compress: compress,
		entries:  make(map[string]memEntry),
	}
}

// NewMemoryStoreFromBlobs 从 Capsule.Blobs 原始映射快速构建并校验内存 CAS 实例。
func NewMemoryStoreFromBlobs(blobs map[string][]byte, compress bool) (*MemoryStore, error) {
	ms := NewMemoryStore(compress)
	if err := ms.ImportBlobs(blobs); err != nil {
		return nil, err
	}
	return ms, nil
}

// Put 计算 SHA-256 并存入内存对象池，相同内容自动去重。
func (m *MemoryStore) Put(data []byte) (string, error) {
	hash := HashBytes(data)

	m.mu.RLock()
	_, exists := m.entries[hash]
	m.mu.RUnlock()
	if exists {
		return hash, nil
	}

	var stored []byte
	compressed := false
	if m.compress && len(data) > 0 {
		gz, err := compressGzip(data)
		if err != nil {
			return "", err
		}
		stored = gz
		compressed = true
	} else {
		stored = make([]byte, len(data))
		copy(stored, data)
	}

	m.mu.Lock()
	if _, exists := m.entries[hash]; !exists {
		m.entries[hash] = memEntry{
			payload:      stored,
			compressed:   compressed,
			logicalBytes: len(data),
		}
	}
	m.mu.Unlock()
	return hash, nil
}

// Get 读取对象并在返回前执行解压与 SHA-256 完整性校验。
func (m *MemoryStore) Get(hash string) ([]byte, error) {
	norm, err := normalizeHash(hash)
	if err != nil {
		return nil, err
	}

	m.mu.RLock()
	entry, ok := m.entries[norm]
	m.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, norm)
	}

	var raw []byte
	if entry.compressed {
		raw, err = decompressGzip(entry.payload)
		if err != nil {
			return nil, fmt.Errorf("cas: gzip decompress %s: %w", norm, err)
		}
	} else {
		raw = make([]byte, len(entry.payload))
		copy(raw, entry.payload)
	}

	if err := verifyHash(norm, raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// Has 判断指定哈希是否存在于内存存储中。
func (m *MemoryStore) Has(hash string) bool {
	norm, err := normalizeHash(hash)
	if err != nil {
		return false
	}
	m.mu.RLock()
	_, ok := m.entries[norm]
	m.mu.RUnlock()
	return ok
}

// Delete 从内存存储中移除指定对象。
func (m *MemoryStore) Delete(hash string) error {
	norm, err := normalizeHash(hash)
	if err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.entries, norm)
	m.mu.Unlock()
	return nil
}

// Hashes 返回按字典序排列的全部对象哈希列表。
func (m *MemoryStore) Hashes() ([]string, error) {
	m.mu.RLock()
	out := make([]string, 0, len(m.entries))
	for h := range m.entries {
		out = append(out, h)
	}
	m.mu.RUnlock()
	sort.Strings(out)
	return out, nil
}

// ExportBlobs 导出全部校验通过的原始未压缩字节映射（适用于组装 Capsule.Blobs）。
func (m *MemoryStore) ExportBlobs() (map[string][]byte, error) {
	hashes, err := m.Hashes()
	if err != nil {
		return nil, err
	}
	out := make(map[string][]byte, len(hashes))
	for _, h := range hashes {
		raw, err := m.Get(h)
		if err != nil {
			return nil, err
		}
		out[h] = raw
	}
	return out, nil
}

// ImportBlobs 导入原始字节映射，逐项执行哈希完整性校验后写入存储。
func (m *MemoryStore) ImportBlobs(blobs map[string][]byte) error {
	for h, raw := range blobs {
		norm, err := normalizeHash(h)
		if err != nil {
			return err
		}
		if err := verifyHash(norm, raw); err != nil {
			return err
		}
		if _, err := m.Put(raw); err != nil {
			return err
		}
	}
	return nil
}

// Stats 返回内存对象池的逻辑与物理容量统计。
func (m *MemoryStore) Stats() Stats {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var s Stats
	s.ObjectCount = len(m.entries)
	for _, e := range m.entries {
		s.LogicalBytes += int64(e.logicalBytes)
		s.PhysicalBytes += int64(len(e.payload))
	}
	return s
}

// corruptForTest 仅用于包内单测注入字节损坏以验证完整性校验拦截能力。
func (m *MemoryStore) corruptForTest(hash string, badPayload []byte, compressed bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries[hash] = memEntry{
		payload:      badPayload,
		compressed:   compressed,
		logicalBytes: len(badPayload),
	}
}

// 磁盘存储内部封装头：1 字节编码标志（0x00=原始字节, 0x01=gzip压缩），避免内容本身恰以 0x1f 0x8b 开头造成歧义。
const (
	diskCodecRaw  byte = 0x00
	diskCodecGzip byte = 0x01
)

// DiskStore 实现基于两级前缀分片目录的持久化内容寻址对象存储。
// 目录布局：<rootDir>/objects/<hash[0:2]>/<hash[2:64]>
type DiskStore struct {
	mu       sync.RWMutex
	rootDir  string
	compress bool
}

// NewDiskStore 初始化并返回磁盘 CAS 实例，自动创建 objects 根目录。
func NewDiskStore(rootDir string, compress bool) (*DiskStore, error) {
	objRoot := filepath.Join(rootDir, "objects")
	if err := os.MkdirAll(objRoot, 0o755); err != nil {
		return nil, fmt.Errorf("cas: create objects dir: %w", err)
	}
	return &DiskStore{
		rootDir:  rootDir,
		compress: compress,
	}, nil
}

func (d *DiskStore) objectPath(normHash string) string {
	return filepath.Join(d.rootDir, "objects", normHash[:2], normHash[2:])
}

// Put 将对象持久化写入分片磁盘文件，已存在时直接幂等跳过。
func (d *DiskStore) Put(data []byte) (string, error) {
	hash := HashBytes(data)
	targetPath := d.objectPath(hash)

	d.mu.RLock()
	_, statErr := os.Stat(targetPath)
	d.mu.RUnlock()
	if statErr == nil {
		return hash, nil
	}

	var encoded []byte
	if d.compress {
		gz, err := compressGzip(data)
		if err != nil {
			return "", err
		}
		encoded = make([]byte, 1+len(gz))
		encoded[0] = diskCodecGzip
		copy(encoded[1:], gz)
	} else {
		encoded = make([]byte, 1+len(data))
		encoded[0] = diskCodecRaw
		copy(encoded[1:], data)
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if _, err := os.Stat(targetPath); err == nil {
		return hash, nil
	}

	shardDir := filepath.Dir(targetPath)
	if err := os.MkdirAll(shardDir, 0o755); err != nil {
		return "", fmt.Errorf("cas: create shard dir: %w", err)
	}

	tmpFile, err := os.CreateTemp(shardDir, ".tmp-"+hash[:8]+"-*")
	if err != nil {
		return "", fmt.Errorf("cas: create temp object: %w", err)
	}
	tmpName := tmpFile.Name()

	if _, err := tmpFile.Write(encoded); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("cas: write temp object: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("cas: close temp object: %w", err)
	}

	if err := os.Rename(tmpName, targetPath); err != nil {
		// Windows 下若并发进程已落盘同名文件，幂等清理临时文件即可。
		if _, statErr := os.Stat(targetPath); statErr == nil {
			_ = os.Remove(tmpName)
			return hash, nil
		}
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("cas: commit object %s: %w", hash, err)
	}
	return hash, nil
}

// Get 从磁盘读取对象，按编码标志解压并执行严格 SHA-256 完整性校验。
func (d *DiskStore) Get(hash string) ([]byte, error) {
	norm, err := normalizeHash(hash)
	if err != nil {
		return nil, err
	}
	targetPath := d.objectPath(norm)

	d.mu.RLock()
	encoded, err := os.ReadFile(targetPath)
	d.mu.RUnlock()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, norm)
		}
		return nil, fmt.Errorf("cas: read disk object %s: %w", norm, err)
	}

	if len(encoded) == 0 {
		return nil, fmt.Errorf("%w: empty disk payload for %s", ErrIntegrityMismatch, norm)
	}

	var raw []byte
	switch encoded[0] {
	case diskCodecRaw:
		raw = make([]byte, len(encoded)-1)
		copy(raw, encoded[1:])
	case diskCodecGzip:
		raw, err = decompressGzip(encoded[1:])
		if err != nil {
			return nil, fmt.Errorf("%w: gzip corrupt for %s: %v", ErrIntegrityMismatch, norm, err)
		}
	default:
		return nil, fmt.Errorf("%w: unknown disk codec 0x%02x for %s", ErrIntegrityMismatch, encoded[0], norm)
	}

	if err := verifyHash(norm, raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// Has 判断对象文件是否存在于磁盘 CAS 中。
func (d *DiskStore) Has(hash string) bool {
	norm, err := normalizeHash(hash)
	if err != nil {
		return false
	}
	d.mu.RLock()
	_, statErr := os.Stat(d.objectPath(norm))
	d.mu.RUnlock()
	return statErr == nil
}

// Delete 从磁盘移除指定哈希对象。
func (d *DiskStore) Delete(hash string) error {
	norm, err := normalizeHash(hash)
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	err = os.Remove(d.objectPath(norm))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Hashes 遍历分片目录并返回按字典序排列的全部对象哈希。
func (d *DiskStore) Hashes() ([]string, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	objRoot := filepath.Join(d.rootDir, "objects")
	shards, err := os.ReadDir(objRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	var out []string
	for _, shard := range shards {
		if !shard.IsDir() || len(shard.Name()) != 2 {
			continue
		}
		prefix := shard.Name()
		entries, err := os.ReadDir(filepath.Join(objRoot, prefix))
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if entry.IsDir() || strings.HasPrefix(entry.Name(), ".tmp-") {
				continue
			}
			cand := prefix + entry.Name()
			if ValidateHash(cand) == nil {
				out = append(out, strings.ToLower(cand))
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

// ExportBlobs 导出磁盘 CAS 中全部对象（校验后解压）为内存哈希表。
func (d *DiskStore) ExportBlobs() (map[string][]byte, error) {
	hashes, err := d.Hashes()
	if err != nil {
		return nil, err
	}
	out := make(map[string][]byte, len(hashes))
	for _, h := range hashes {
		raw, err := d.Get(h)
		if err != nil {
			return nil, err
		}
		out[h] = raw
	}
	return out, nil
}

// ImportBlobs 校验并批量写入原始对象至磁盘存储。
func (d *DiskStore) ImportBlobs(blobs map[string][]byte) error {
	for h, raw := range blobs {
		norm, err := normalizeHash(h)
		if err != nil {
			return err
		}
		if err := verifyHash(norm, raw); err != nil {
			return err
		}
		if _, err := d.Put(raw); err != nil {
			return err
		}
	}
	return nil
}

// Stats 扫描磁盘分片统计对象总数、解压后逻辑大小与磁盘物理大小。
func (d *DiskStore) Stats() Stats {
	hashes, err := d.Hashes()
	if err != nil {
		return Stats{}
	}
	var s Stats
	s.ObjectCount = len(hashes)
	for _, h := range hashes {
		p := d.objectPath(h)
		if fi, err := os.Stat(p); err == nil {
			s.PhysicalBytes += fi.Size()
		}
		if raw, err := d.Get(h); err == nil {
			s.LogicalBytes += int64(len(raw))
		}
	}
	return s
}
