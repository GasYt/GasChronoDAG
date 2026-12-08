package merkle

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chronodag/chronodag/internal/cas"
	"github.com/chronodag/chronodag/pkg/schema"
)

// countingStore 包装 cas.Store 统计 Get 调用次数，用于实证 DiffTrees 对未变更目录子树的 O(1) 剪枝跳过。
type countingStore struct {
	cas.Store
	gets int
}

func (c *countingStore) Get(hash string) ([]byte, error) {
	c.gets++
	return c.Store.Get(hash)
}

func TestSnapshotIgnoreDiffPruningAndMaterialize(t *testing.T) {
	ws := t.TempDir()
	store := cas.NewMemoryStore(true)

	writeWS := func(rel, content string) {
		t.Helper()
		p := filepath.Join(ws, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}

	// 写入正常源码目录 + 应被自动忽略的 .git / node_modules / .chronodag
	writeWS("pkg/auth/jwt.go", "package auth\n\nfunc Verify(tok string) bool {\n\treturn tok != \"\"\n}\n")
	writeWS("pkg/unchanged/a.go", "package unchanged\nconst A = 1\n")
	writeWS("pkg/unchanged/sub/b.go", "package sub\nconst B = 2\n")
	writeWS("README.md", "# Demo\n")
	writeWS(".git/HEAD", "ref: refs/heads/main\n")
	writeWS("node_modules/pkg/index.js", "module.exports = {}\n")
	writeWS(".chronodag/state.json", "{}\n")

	tree1, err := SnapshotDir(store, ws)
	if err != nil {
		t.Fatalf("SnapshotDir 1 failed: %v", err)
	}

	files1, err := FlattenFiles(store, tree1)
	if err != nil {
		t.Fatalf("FlattenFiles failed: %v", err)
	}
	if len(files1) != 4 {
		t.Fatalf("expected 4 tracked files (ignoring .git/node_modules/.chronodag), got %d: %+v", len(files1), files1)
	}
	for _, f := range files1 {
		if strings.Contains(f.Path, "\\") {
			t.Fatalf("file path not normalized to slash: %s", f.Path)
		}
	}

	// 验证磁盘快照哈希与虚拟内存快照哈希 100% 一致
	virtualTree1, err := SnapshotVirtual(cas.NewMemoryStore(false), map[string][]byte{
		`pkg\auth\jwt.go`:        []byte("package auth\n\nfunc Verify(tok string) bool {\n\treturn tok != \"\"\n}\n"),
		"pkg/unchanged/a.go":     []byte("package unchanged\nconst A = 1\n"),
		"pkg/unchanged/sub/b.go": []byte("package sub\nconst B = 2\n"),
		"README.md":              []byte("# Demo\n"),
		".git/HEAD":              []byte("ignored"),
	})
	if err != nil || virtualTree1 != tree1 {
		t.Fatalf("SnapshotVirtual hash (%s) != SnapshotDir hash (%s), err=%v", virtualTree1, tree1, err)
	}

	// 修改 jwt.go、删除 README.md、新增 config.yaml，保持 pkg/unchanged 整棵子树完全不动
	writeWS("pkg/auth/jwt.go", "package auth\n\nimport \"errors\"\n\nfunc Verify(tok string) error {\n\tif tok == \"\" {\n\t\treturn errors.New(\"empty\")\n\t}\n\treturn nil\n}\n")
	_ = os.Remove(filepath.Join(ws, "README.md"))
	writeWS("config/app.yaml", "jwt_clock_skew: 30s\n")

	tree2, err := SnapshotDir(store, ws)
	if err != nil {
		t.Fatalf("SnapshotDir 2 failed: %v", err)
	}

	cs := &countingStore{Store: store}
	diffs, err := DiffTrees(cs, tree1, tree2)
	if err != nil {
		t.Fatalf("DiffTrees failed: %v", err)
	}
	if len(diffs) != 3 {
		t.Fatalf("expected 3 diff entries, got %d: %+v", len(diffs), diffs)
	}

	// 验证 pkg/unchanged 子树未被展开读取（总读取次数仅涉及 root、pkg、pkg/auth、config 以及变更文件本身）
	if cs.gets > 12 {
		t.Fatalf("expected subtree pruning to keep CAS reads minimal, got %d reads", cs.gets)
	}

	statusByPath := map[string]schema.FSDiffEntry{}
	for _, d := range diffs {
		statusByPath[d.Path] = d
	}
	if statusByPath["README.md"].Status != schema.FSDiffDeleted || statusByPath["README.md"].LinesRemoved != 1 {
		t.Fatalf("unexpected README.md diff: %+v", statusByPath["README.md"])
	}
	if statusByPath["config/app.yaml"].Status != schema.FSDiffAdded || statusByPath["config/app.yaml"].LinesAdded != 1 {
		t.Fatalf("unexpected config/app.yaml diff: %+v", statusByPath["config/app.yaml"])
	}
	jwtDiff := statusByPath["pkg/auth/jwt.go"]
	if jwtDiff.Status != schema.FSDiffModified || !strings.Contains(jwtDiff.UnifiedDiff, "@@") || !strings.Contains(jwtDiff.UnifiedDiff, "+import \"errors\"") {
		t.Fatalf("unexpected jwt.go unified diff:\n%s", jwtDiff.UnifiedDiff)
	}

	// 验证 Materialize 安全回滚至 tree1：应恢复 README.md 与旧版 jwt.go，删除新增的 config/app.yaml，同时保留 .git/HEAD
	if err := Materialize(store, tree1, ws); err != nil {
		t.Fatalf("Materialize to tree1 failed: %v", err)
	}
	treeAfterRollback, err := SnapshotDir(store, ws)
	if err != nil {
		t.Fatalf("SnapshotDir after rollback failed: %v", err)
	}
	if treeAfterRollback != tree1 {
		t.Fatalf("workspace root hash after rollback (%s) != original tree1 (%s)", treeAfterRollback, tree1)
	}
	if _, err := os.Stat(filepath.Join(ws, ".git", "HEAD")); err != nil {
		t.Fatalf("Materialize must preserve ignored .git directory, got err: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ws, "config", "app.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected extraneous config/app.yaml to be cleaned up")
	}
}

func TestPathTraversalDefense(t *testing.T) {
	if _, err := NormalizeRelPath("../etc/passwd"); !errors.Is(err, ErrPathTraversal) {
		t.Fatalf("expected ErrPathTraversal on ../etc/passwd, got %v", err)
	}
	if _, err := NormalizeRelPath(`C:\Windows\System32`); !errors.Is(err, ErrPathTraversal) {
		t.Fatalf("expected ErrPathTraversal on Windows absolute path, got %v", err)
	}

	// 手工伪造恶意 TreeNode 注入 CAS 并验证 FlattenFiles / Materialize 严格拦截
	store := cas.NewMemoryStore(false)
	maliciousJSON := []byte(`{"format":"chronodag.merkle.tree.v1","entries":[{"name":"..","kind":"file","hash":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"}]}`)
	badHash, _ := store.Put(maliciousJSON)
	if err := Materialize(store, badHash, t.TempDir()); !errors.Is(err, ErrPathTraversal) {
		t.Fatalf("expected Materialize to block malicious tree entry '..', got %v", err)
	}
}
