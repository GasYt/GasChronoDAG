package atrace

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chronodag/chronodag/internal/cas"
	"github.com/chronodag/chronodag/pkg/schema"
)

func TestEncodeDecodeDeterminismAndTamperDetection(t *testing.T) {
	blobA := []byte(strings.Repeat("package main\nfunc main() {}\n", 50))
	blobB := []byte(`{"format":"chronodag.merkle.tree.v1","entries":[]}`)
	hashA := cas.HashBytes(blobA)
	hashB := cas.HashBytes(blobB)

	ts := time.Date(2026, 12, 8, 2, 30, 0, 0, time.UTC)
	cap := &schema.Capsule{
		Version:       schema.CapsuleVersionV1,
		ID:            "cap-atrace-01",
		Name:          "atrace-roundtrip",
		Description:   "验证 .atrace 二进制容器确定性与防篡改校验",
		CreatedAt:     ts,
		RootNodeID:    "n1",
		DefaultBranch: "main",
		Branches: map[string]*schema.Branch{
			"main": {Name: "main", HeadNodeID: "n1", Status: schema.BranchStatusPassed},
		},
		Nodes: map[string]*schema.ExecutionNode{
			"n1": {
				ID:         "n1",
				Branch:     "main",
				Step:       1,
				Timestamp:  ts,
				Kind:       schema.NodeKindFSCheckpoint,
				Label:      "checkpoint",
				FSTreeHash: hashB,
			},
		},
		Blobs: map[string][]byte{
			hashA: blobA,
			hashB: blobB,
		},
	}

	raw1, err := Encode(cap)
	if err != nil {
		t.Fatalf("Encode 1 failed: %v", err)
	}
	raw2, err := Encode(cap)
	if err != nil {
		t.Fatalf("Encode 2 failed: %v", err)
	}
	if !bytes.Equal(raw1, raw2) {
		t.Fatalf("expected deterministic byte-identical .atrace output")
	}
	if string(raw1[:5]) != MagicV1 {
		t.Fatalf("expected magic %q, got %q", MagicV1, string(raw1[:5]))
	}

	// SaveFile + LoadFile 磁盘往返验证
	outFile := filepath.Join(t.TempDir(), "nested", "sample.atrace")
	if err := SaveFile(outFile, cap); err != nil {
		t.Fatalf("SaveFile failed: %v", err)
	}
	loaded, err := LoadFile(outFile)
	if err != nil {
		t.Fatalf("LoadFile failed: %v", err)
	}
	if loaded.ID != cap.ID || len(loaded.Blobs) != 2 {
		t.Fatalf("loaded capsule mismatch: id=%s blobs=%d", loaded.ID, len(loaded.Blobs))
	}
	if !bytes.Equal(loaded.Blobs[hashA], blobA) {
		t.Fatalf("blobA content mismatch after roundtrip")
	}

	// 翻转中间任意 1 个字节，必须触发 ErrChecksumMismatch
	tampered := make([]byte, len(raw1))
	copy(tampered, raw1)
	tampered[len(tampered)/2] ^= 0xFF
	if _, err := Decode(tampered); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("expected ErrChecksumMismatch on bit-flip, got %v", err)
	}

	// 破坏魔数，必须触发 ErrInvalidMagic
	badMagic := make([]byte, len(raw1))
	copy(badMagic, raw1)
	badMagic[0] = 'X'
	if _, err := Decode(badMagic); !errors.Is(err, ErrInvalidMagic) {
		t.Fatalf("expected ErrInvalidMagic, got %v", err)
	}
}
