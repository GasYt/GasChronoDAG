package cas

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func runStoreSuite(t *testing.T, s Store) {
	t.Helper()

	payloadA := []byte(strings.Repeat("package auth\nfunc VerifyJWT() bool { return true }\n", 64))
	payloadB := []byte("short config: {\"exp\": 3600}")

	hashA, err := s.Put(payloadA)
	if err != nil {
		t.Fatalf("Put A failed: %v", err)
	}
	// 重复写入应幂等返回相同哈希且不增加对象数
	hashA2, err := s.Put(payloadA)
	if err != nil || hashA != hashA2 {
		t.Fatalf("idempotent Put mismatch: %s vs %s (err=%v)", hashA, hashA2, err)
	}

	hashB, err := s.Put(payloadB)
	if err != nil {
		t.Fatalf("Put B failed: %v", err)
	}

	if !s.Has(hashA) || !s.Has(hashB) {
		t.Fatalf("Has returned false for stored objects")
	}

	gotA, err := s.Get(hashA)
	if err != nil || !bytes.Equal(gotA, payloadA) {
		t.Fatalf("Get A mismatch: err=%v", err)
	}
	gotB, err := s.Get(hashB)
	if err != nil || !bytes.Equal(gotB, payloadB) {
		t.Fatalf("Get B mismatch: err=%v", err)
	}

	stats := s.Stats()
	if stats.ObjectCount != 2 {
		t.Fatalf("expected 2 objects, got %d", stats.ObjectCount)
	}

	blobs, err := s.ExportBlobs()
	if err != nil || len(blobs) != 2 {
		t.Fatalf("ExportBlobs failed: len=%d err=%v", len(blobs), err)
	}

	if err := s.Delete(hashB); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if s.Has(hashB) {
		t.Fatalf("expected hashB to be deleted")
	}
	if _, err := s.Get(hashB); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestMemoryStoreAndCompression(t *testing.T) {
	ms := NewMemoryStore(true)
	runStoreSuite(t, ms)

	// 验证重复文本压缩后物理体积显著小于逻辑体积
	stats := ms.Stats()
	if stats.PhysicalBytes >= stats.LogicalBytes {
		t.Fatalf("expected compressed physical bytes (%d) < logical bytes (%d)", stats.PhysicalBytes, stats.LogicalBytes)
	}

	// 验证完整性校验能够捕获字节损坏
	hashes, _ := ms.Hashes()
	target := hashes[0]
	ms.corruptForTest(target, []byte("tampered-raw-bytes"), false)
	if _, err := ms.Get(target); !errors.Is(err, ErrIntegrityMismatch) {
		t.Fatalf("expected ErrIntegrityMismatch on corrupted memory object, got %v", err)
	}
}

func TestDiskStoreAndIntegrityCheck(t *testing.T) {
	dir := t.TempDir()
	ds, err := NewDiskStore(dir, true)
	if err != nil {
		t.Fatalf("NewDiskStore failed: %v", err)
	}
	runStoreSuite(t, ds)

	// 篡改磁盘底层文件以验证 SHA-256 完整性防线
	hashes, err := ds.Hashes()
	if err != nil || len(hashes) == 0 {
		t.Fatalf("Hashes failed: %v", err)
	}
	target := hashes[0]
	objFile := filepath.Join(dir, "objects", target[:2], target[2:])
	// 写入非法篡改的 raw 编码帧
	bad := append([]byte{diskCodecRaw}, []byte("corrupted-on-disk")...)
	if err := os.WriteFile(objFile, bad, 0o644); err != nil {
		t.Fatalf("WriteFile tamper failed: %v", err)
	}
	if _, err := ds.Get(target); !errors.Is(err, ErrIntegrityMismatch) {
		t.Fatalf("expected ErrIntegrityMismatch on tampered disk object, got %v", err)
	}
}

func TestConcurrentCASAccess(t *testing.T) {
	ms := NewMemoryStore(true)
	ds, err := NewDiskStore(t.TempDir(), true)
	if err != nil {
		t.Fatalf("NewDiskStore: %v", err)
	}

	for _, store := range []Store{ms, ds} {
		var wg sync.WaitGroup
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				data := []byte(strings.Repeat("concurrent-blob-", 20) + string(rune('A'+(id%4))))
				h, err := store.Put(data)
				if err != nil {
					t.Errorf("Put err: %v", err)
					return
				}
				got, err := store.Get(h)
				if err != nil || !bytes.Equal(got, data) {
					t.Errorf("Get mismatch err=%v", err)
				}
			}(i)
		}
		wg.Wait()
	}
}
