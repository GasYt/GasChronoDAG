// Package merkle 实现工作区确定性分层 Merkle 目录树快照、
// O(变更子树) 剪枝 DiffTrees（产出标准行级 Unified Diff）与防路径逃逸的安全磁盘回滚 Materialize。
// 所有路径均强制使用 filepath.ToSlash 归一化为 POSIX 斜杠风格，保证 Windows/Linux/macOS/WASM 哈希完全一致。
package merkle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/chronodag/chronodag/internal/cas"
	"github.com/chronodag/chronodag/pkg/schema"
)

const (
	// TreeFormatV1 标识规范化分层目录树 JSON 对象，防止与用户工作区普通 JSON 文件发生哈希语义混淆。
	TreeFormatV1 = "chronodag.merkle.tree.v1"

	EntryKindFile = "file"
	EntryKindTree = "tree"
)

var (
	// ErrPathTraversal 表示检测到越界路径段（如 ".." 或绝对路径），拒绝磁盘回滚。
	ErrPathTraversal = errors.New("merkle: unsafe path traversal detected")
	// ErrInvalidTreeObject 表示 CAS 中的树对象格式非法。
	ErrInvalidTreeObject = errors.New("merkle: invalid tree object format")
	// ErrEntryNotFound 表示指定相对路径在快照树中不存在。
	ErrEntryNotFound = errors.New("merkle: file path not found in tree")
)

// DefaultIgnoredNames 定义快照扫描与磁盘回滚时默认跳过的目录/文件名称集合。
var DefaultIgnoredNames = map[string]bool{
	".git":         true,
	"node_modules": true,
	".chronodag":   true,
}

// TreeEntry 表示单个目录节点下的直接子项（文件或子目录树）。
type TreeEntry struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Hash string `json:"hash"`
	Mode uint32 `json:"mode,omitempty"`
	Size int64  `json:"size,omitempty"`
}

// TreeNode 表示单个目录层级的有序 Merkle 树节点。
type TreeNode struct {
	Format  string      `json:"format"`
	Entries []TreeEntry `json:"entries"`
}

// FlatFileEntry 表示展开后的快照文件元数据（路径已统一为正斜杠）。
type FlatFileEntry struct {
	Path string `json:"path"`
	Hash string `json:"hash"`
	Mode uint32 `json:"mode"`
	Size int64  `json:"size"`
}

// NormalizeRelPath 将任意相对路径用 filepath.ToSlash 强制归一化为干净的 POSIX 相对路径，并校验安全性。
func NormalizeRelPath(rel string) (string, error) {
	slashed := filepath.ToSlash(strings.TrimSpace(rel))
	// 同时兼容 Windows 反斜杠在非 Windows 目标（如 GOOS=js GOARCH=wasm）下的归一化
	slashed = strings.ReplaceAll(slashed, "\\", "/")
	slashed = strings.TrimPrefix(slashed, "./")
	if slashed == "" || slashed == "." {
		return "", nil
	}
	if strings.HasPrefix(slashed, "/") || (len(slashed) >= 2 && slashed[1] == ':') {
		return "", fmt.Errorf("%w: absolute path %q", ErrPathTraversal, rel)
	}
	parts := strings.Split(slashed, "/")
	cleanParts := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" || p == "." {
			continue
		}
		if p == ".." {
			return "", fmt.Errorf("%w: parent traversal in %q", ErrPathTraversal, rel)
		}
		cleanParts = append(cleanParts, p)
	}
	return strings.Join(cleanParts, "/"), nil
}

// ShouldIgnorePath 判断归一化相对路径是否命中默认忽略目录（.git / node_modules / .chronodag）。
func ShouldIgnorePath(slashRelPath string) bool {
	if slashRelPath == "" {
		return false
	}
	for _, seg := range strings.Split(slashRelPath, "/") {
		if DefaultIgnoredNames[seg] {
			return true
		}
	}
	return false
}

func normalizeMode(fi os.FileInfo) uint32 {
	if fi != nil && (fi.Mode()&0o111) != 0 {
		return 0o755
	}
	return 0o644
}

func storeTreeNode(store cas.Store, entries []TreeEntry) (string, error) {
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name < entries[j].Name
	})
	node := TreeNode{
		Format:  TreeFormatV1,
		Entries: entries,
	}
	raw, err := json.Marshal(node)
	if err != nil {
		return "", fmt.Errorf("merkle: marshal tree node: %w", err)
	}
	return store.Put(raw)
}

// LoadTreeNode 从 CAS 存储中加载并校验单个目录层级节点。
// 若 treeHash 为空字符串，视为空目录树返回零条目节点。
func LoadTreeNode(store cas.Store, treeHash string) (*TreeNode, error) {
	if treeHash == "" {
		return &TreeNode{Format: TreeFormatV1, Entries: nil}, nil
	}
	raw, err := store.Get(treeHash)
	if err != nil {
		return nil, err
	}
	var node TreeNode
	if err := json.Unmarshal(raw, &node); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidTreeObject, err)
	}
	if node.Format != TreeFormatV1 {
		return nil, fmt.Errorf("%w: unexpected format %q", ErrInvalidTreeObject, node.Format)
	}
	return &node, nil
}

// SnapshotDir 递归扫描磁盘工作区目录，构建分层 Merkle 目录树并将所有文件与目录节点存入 CAS，返回根树哈希。
// 自动跳过 .git、node_modules、.chronodag 以及非常规符号链接文件。
func SnapshotDir(store cas.Store, rootDir string) (string, error) {
	cleanRoot := filepath.Clean(rootDir)
	return snapshotDirRecursive(store, cleanRoot, "")
}

func snapshotDirRecursive(store cas.Store, absDir string, relSlashDir string) (string, error) {
	dirEntries, err := os.ReadDir(absDir)
	if err != nil {
		return "", fmt.Errorf("merkle: read dir %s: %w", absDir, err)
	}

	entries := make([]TreeEntry, 0, len(dirEntries))
	for _, de := range dirEntries {
		name := de.Name()
		if DefaultIgnoredNames[name] {
			continue
		}
		var childRel string
		if relSlashDir == "" {
			childRel = filepath.ToSlash(name)
		} else {
			childRel = path.Join(relSlashDir, filepath.ToSlash(name))
		}
		if ShouldIgnorePath(childRel) {
			continue
		}

		childAbs := filepath.Join(absDir, name)
		// 跳过软链接以避免目录环与跨工作区越界读取
		if de.Type()&os.ModeSymlink != 0 {
			continue
		}

		if de.IsDir() {
			subHash, err := snapshotDirRecursive(store, childAbs, childRel)
			if err != nil {
				return "", err
			}
			entries = append(entries, TreeEntry{
				Name: name,
				Kind: EntryKindTree,
				Hash: subHash,
			})
			continue
		}

		if !de.Type().IsRegular() {
			info, err := de.Info()
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
		}

		content, err := os.ReadFile(childAbs)
		if err != nil {
			return "", fmt.Errorf("merkle: read file %s: %w", childAbs, err)
		}
		info, err := de.Info()
		if err != nil {
			return "", fmt.Errorf("merkle: stat file %s: %w", childAbs, err)
		}
		fileHash, err := store.Put(content)
		if err != nil {
			return "", err
		}
		entries = append(entries, TreeEntry{
			Name: name,
			Kind: EntryKindFile,
			Hash: fileHash,
			Mode: normalizeMode(info),
			Size: int64(len(content)),
		})
	}

	return storeTreeNode(store, entries)
}

type virtualDir struct {
	subdirs map[string]*virtualDir
	files   map[string][]byte
}

func newVirtualDir() *virtualDir {
	return &virtualDir{
		subdirs: make(map[string]*virtualDir),
		files:   make(map[string][]byte),
	}
}

// SnapshotVirtual 从内存文件映射（相对路径 -> 字节内容）构建与 SnapshotDir 完全等价的分层 Merkle 目录树。
// 适用于零磁盘开销的 WASM 沙箱、单元测试与演示胶囊生成器。
func SnapshotVirtual(store cas.Store, files map[string][]byte) (string, error) {
	root := newVirtualDir()
	for rawPath, content := range files {
		normPath, err := NormalizeRelPath(rawPath)
		if err != nil {
			return "", err
		}
		if normPath == "" || ShouldIgnorePath(normPath) {
			continue
		}
		parts := strings.Split(normPath, "/")
		curr := root
		for i := 0; i < len(parts)-1; i++ {
			seg := parts[i]
			next, ok := curr.subdirs[seg]
			if !ok {
				next = newVirtualDir()
				curr.subdirs[seg] = next
			}
			curr = next
		}
		fileName := parts[len(parts)-1]
		buf := make([]byte, len(content))
		copy(buf, content)
		curr.files[fileName] = buf
	}
	return storeVirtualRecursive(store, root)
}

func storeVirtualRecursive(store cas.Store, dir *virtualDir) (string, error) {
	entries := make([]TreeEntry, 0, len(dir.subdirs)+len(dir.files))
	for name, sub := range dir.subdirs {
		subHash, err := storeVirtualRecursive(store, sub)
		if err != nil {
			return "", err
		}
		entries = append(entries, TreeEntry{
			Name: name,
			Kind: EntryKindTree,
			Hash: subHash,
		})
	}
	for name, content := range dir.files {
		h, err := store.Put(content)
		if err != nil {
			return "", err
		}
		entries = append(entries, TreeEntry{
			Name: name,
			Kind: EntryKindFile,
			Hash: h,
			Mode: 0o644,
			Size: int64(len(content)),
		})
	}
	return storeTreeNode(store, entries)
}

// FlattenFiles 递归展开某棵 Merkle 树快照下的全部文件条目（按归一化正斜杠相对路径字典序排列）。
func FlattenFiles(store cas.Store, rootHash string) ([]FlatFileEntry, error) {
	var out []FlatFileEntry
	if err := flattenRecursive(store, rootHash, "", &out); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Path < out[j].Path
	})
	return out, nil
}

func flattenRecursive(store cas.Store, treeHash string, prefix string, out *[]FlatFileEntry) error {
	if treeHash == "" {
		return nil
	}
	node, err := LoadTreeNode(store, treeHash)
	if err != nil {
		return err
	}
	for _, entry := range node.Entries {
		if entry.Name == "" || strings.Contains(entry.Name, "/") || strings.Contains(entry.Name, "\\") || entry.Name == "." || entry.Name == ".." {
			return fmt.Errorf("%w: illegal tree entry name %q", ErrPathTraversal, entry.Name)
		}
		var rel string
		if prefix == "" {
			rel = entry.Name
		} else {
			rel = prefix + "/" + entry.Name
		}
		switch entry.Kind {
		case EntryKindTree:
			if err := flattenRecursive(store, entry.Hash, rel, out); err != nil {
				return err
			}
		case EntryKindFile:
			*out = append(*out, FlatFileEntry{
				Path: rel,
				Hash: entry.Hash,
				Mode: entry.Mode,
				Size: entry.Size,
			})
		default:
			return fmt.Errorf("%w: unknown entry kind %q", ErrInvalidTreeObject, entry.Kind)
		}
	}
	return nil
}

// ReadFileAtTree 在给定根树哈希下按相对路径逐级定位并读取文件内容，时间复杂度 O(目录深度)。
func ReadFileAtTree(store cas.Store, rootHash string, relPath string) ([]byte, error) {
	norm, err := NormalizeRelPath(relPath)
	if err != nil {
		return nil, err
	}
	if norm == "" || rootHash == "" {
		return nil, fmt.Errorf("%w: %s", ErrEntryNotFound, relPath)
	}
	parts := strings.Split(norm, "/")
	currHash := rootHash
	for i, seg := range parts {
		node, err := LoadTreeNode(store, currHash)
		if err != nil {
			return nil, err
		}
		found := false
		for _, entry := range node.Entries {
			if entry.Name != seg {
				continue
			}
			if i == len(parts)-1 {
				if entry.Kind != EntryKindFile {
					return nil, fmt.Errorf("%w: %s is a directory", ErrEntryNotFound, norm)
				}
				return store.Get(entry.Hash)
			}
			if entry.Kind != EntryKindTree {
				return nil, fmt.Errorf("%w: %s parent is not a directory", ErrEntryNotFound, norm)
			}
			currHash = entry.Hash
			found = true
			break
		}
		if !found {
			return nil, fmt.Errorf("%w: %s", ErrEntryNotFound, norm)
		}
	}
	return nil, fmt.Errorf("%w: %s", ErrEntryNotFound, norm)
}

// Materialize 将目标工作区安全回滚（物化）至 rootHash 对应的 Merkle 快照状态：
// 1. 严格校验每一层相对路径以杜绝目录穿越（Path Traversal）；
// 2. 保护并跳过被忽略的元数据目录（.git / node_modules / .chronodag）；
// 3. 删除目标快照中不存在的工作区脏文件与空子目录；
// 4. 对哈希一致的未变文件原地跳过磁盘写入，仅原子重写变更或缺失文件。
func Materialize(store cas.Store, rootHash string, targetDir string) error {
	absRoot, err := filepath.Abs(targetDir)
	if err != nil {
		return fmt.Errorf("merkle: resolve target dir: %w", err)
	}
	if err := os.MkdirAll(absRoot, 0o755); err != nil {
		return fmt.Errorf("merkle: ensure target dir: %w", err)
	}

	targetFiles, err := FlattenFiles(store, rootHash)
	if err != nil {
		return err
	}

	desired := make(map[string]FlatFileEntry, len(targetFiles))
	for _, f := range targetFiles {
		norm, err := NormalizeRelPath(f.Path)
		if err != nil || norm == "" {
			return fmt.Errorf("%w: %q", ErrPathTraversal, f.Path)
		}
		if ShouldIgnorePath(norm) {
			continue
		}
		desired[norm] = f
	}

	// 第一步：扫描现有工作区并清理不在目标快照中的文件
	if err := cleanExtraneousFiles(absRoot, "", desired); err != nil {
		return err
	}

	// 第二步：按快照物化缺失或内容不一致的文件
	absRootWithSep := absRoot + string(filepath.Separator)
	for relSlash, entry := range desired {
		destPath := filepath.Join(absRoot, filepath.FromSlash(relSlash))
		cleanDest := filepath.Clean(destPath)
		if cleanDest != absRoot && !strings.HasPrefix(cleanDest, absRootWithSep) {
			return fmt.Errorf("%w: escaped destination %q", ErrPathTraversal, cleanDest)
		}

		// 若现有磁盘文件大小及 SHA-256 均匹配，则零 I/O 写入跳过
		if existing, err := os.ReadFile(cleanDest); err == nil {
			if int64(len(existing)) == entry.Size && cas.HashBytes(existing) == entry.Hash {
				continue
			}
		} else if fi, statErr := os.Stat(cleanDest); statErr == nil && fi.IsDir() {
			// 原位置曾是目录但目标快照中变成了同名文件
			if rmErr := os.RemoveAll(cleanDest); rmErr != nil {
				return fmt.Errorf("merkle: replace dir with file %s: %w", cleanDest, rmErr)
			}
		}

		raw, err := store.Get(entry.Hash)
		if err != nil {
			return fmt.Errorf("merkle: fetch blob %s for %s: %w", entry.Hash, relSlash, err)
		}

		parentDir := filepath.Dir(cleanDest)
		if err := os.MkdirAll(parentDir, 0o755); err != nil {
			return fmt.Errorf("merkle: mkdir %s: %w", parentDir, err)
		}

		mode := os.FileMode(entry.Mode)
		if mode == 0 {
			mode = 0o644
		}
		if err := atomicWriteFile(cleanDest, raw, mode); err != nil {
			return err
		}
	}

	return nil
}

func cleanExtraneousFiles(absDir string, relSlashDir string, desired map[string]FlatFileEntry) error {
	entries, err := os.ReadDir(absDir)
	if err != nil {
		return err
	}
	for _, de := range entries {
		name := de.Name()
		if DefaultIgnoredNames[name] {
			continue
		}
		var childRel string
		if relSlashDir == "" {
			childRel = filepath.ToSlash(name)
		} else {
			childRel = relSlashDir + "/" + filepath.ToSlash(name)
		}
		if ShouldIgnorePath(childRel) {
			continue
		}

		childAbs := filepath.Join(absDir, name)
		if de.IsDir() {
			if err := cleanExtraneousFiles(childAbs, childRel, desired); err != nil {
				return err
			}
			// 若子目录已无任何残留项则顺便清理空目录
			rem, err := os.ReadDir(childAbs)
			if err == nil && len(rem) == 0 {
				_ = os.Remove(childAbs)
			}
			continue
		}

		if _, keep := desired[childRel]; !keep {
			if err := os.Remove(childAbs); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("merkle: remove extraneous file %s: %w", childAbs, err)
			}
		}
	}
	return nil
}

func atomicWriteFile(destPath string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(destPath)
	tmp, err := os.CreateTemp(dir, ".chronodag-mat-*")
	if err != nil {
		return fmt.Errorf("merkle: create temp file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("merkle: write temp file %s: %w", destPath, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("merkle: close temp file %s: %w", destPath, err)
	}
	_ = os.Chmod(tmpName, mode)
	if err := os.Rename(tmpName, destPath); err != nil {
		// Windows 上某些场景覆盖已有只读文件时先移除目标再重命名
		_ = os.Remove(destPath)
		if err2 := os.Rename(tmpName, destPath); err2 != nil {
			_ = os.Remove(tmpName)
			return fmt.Errorf("merkle: atomic rename to %s: %w", destPath, err2)
		}
	}
	return nil
}

// DiffTrees 对比两棵分层 Merkle 树（oldRootHash -> newRootHash），
// 对哈希相同的目录子树执行 O(1) 剪枝跳过，并对变更文件生成真实行级 Unified Diff。
func DiffTrees(store cas.Store, oldRootHash, newRootHash string) ([]schema.FSDiffEntry, error) {
	if oldRootHash == newRootHash {
		return []schema.FSDiffEntry{}, nil
	}
	var out []schema.FSDiffEntry
	if err := diffSubtrees(store, oldRootHash, newRootHash, "", &out); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Path < out[j].Path
	})
	return out, nil
}

func diffSubtrees(store cas.Store, oldHash, newHash, prefix string, out *[]schema.FSDiffEntry) error {
	// 核心优化：分层 Merkle 子树哈希相同时直接 O(1) 跳过整棵目录子树
	if oldHash == newHash {
		return nil
	}

	oldNode, err := LoadTreeNode(store, oldHash)
	if err != nil {
		return err
	}
	newNode, err := LoadTreeNode(store, newHash)
	if err != nil {
		return err
	}

	i, j := 0, 0
	oldEntries := oldNode.Entries
	newEntries := newNode.Entries

	for i < len(oldEntries) || j < len(newEntries) {
		var cmp int
		if i >= len(oldEntries) {
			cmp = 1 // 仅新树存在（新增）
		} else if j >= len(newEntries) {
			cmp = -1 // 仅旧树存在（删除）
		} else if oldEntries[i].Name < newEntries[j].Name {
			cmp = -1
		} else if oldEntries[i].Name > newEntries[j].Name {
			cmp = 1
		} else {
			cmp = 0
		}

		if cmp < 0 {
			oe := oldEntries[i]
			i++
			rel := joinSlash(prefix, oe.Name)
			if err := collectRemovedEntry(store, oe, rel, out); err != nil {
				return err
			}
			continue
		}

		if cmp > 0 {
			ne := newEntries[j]
			j++
			rel := joinSlash(prefix, ne.Name)
			if err := collectAddedEntry(store, ne, rel, out); err != nil {
				return err
			}
			continue
		}

		// 同名条目对比
		oe := oldEntries[i]
		ne := newEntries[j]
		i++
		j++
		rel := joinSlash(prefix, oe.Name)

		if oe.Kind == ne.Kind && oe.Hash == ne.Hash {
			// 文件内容或整棵子目录树完全一致，O(1) 剪枝跳过！
			continue
		}

		if oe.Kind == EntryKindTree && ne.Kind == EntryKindTree {
			if err := diffSubtrees(store, oe.Hash, ne.Hash, rel, out); err != nil {
				return err
			}
			continue
		}

		if oe.Kind == EntryKindFile && ne.Kind == EntryKindFile {
			entry, err := buildFileDiffEntry(store, rel, schema.FSDiffModified, oe.Hash, ne.Hash)
			if err != nil {
				return err
			}
			*out = append(*out, entry)
			continue
		}

		// 类型发生翻转（目录变文件，或文件变目录）：先展开删除旧项，再展开新增新项
		if err := collectRemovedEntry(store, oe, rel, out); err != nil {
			return err
		}
		if err := collectAddedEntry(store, ne, rel, out); err != nil {
			return err
		}
	}

	return nil
}

func joinSlash(prefix, name string) string {
	cleanName := strings.ReplaceAll(filepath.ToSlash(name), "\\", "/")
	if prefix == "" {
		return cleanName
	}
	return prefix + "/" + cleanName
}

func collectRemovedEntry(store cas.Store, oe TreeEntry, rel string, out *[]schema.FSDiffEntry) error {
	if oe.Kind == EntryKindTree {
		return diffSubtrees(store, oe.Hash, "", rel, out)
	}
	entry, err := buildFileDiffEntry(store, rel, schema.FSDiffDeleted, oe.Hash, "")
	if err != nil {
		return err
	}
	*out = append(*out, entry)
	return nil
}

func collectAddedEntry(store cas.Store, ne TreeEntry, rel string, out *[]schema.FSDiffEntry) error {
	if ne.Kind == EntryKindTree {
		return diffSubtrees(store, "", ne.Hash, rel, out)
	}
	entry, err := buildFileDiffEntry(store, rel, schema.FSDiffAdded, "", ne.Hash)
	if err != nil {
		return err
	}
	*out = append(*out, entry)
	return nil
}

func isBinaryPayload(b []byte) bool {
	limit := len(b)
	if limit > 8000 {
		limit = 8000
	}
	return bytes.IndexByte(b[:limit], 0) >= 0
}

func buildFileDiffEntry(store cas.Store, relPath, status, oldHash, newHash string) (schema.FSDiffEntry, error) {
	var oldBytes, newBytes []byte
	var err error
	if oldHash != "" {
		oldBytes, err = store.Get(oldHash)
		if err != nil {
			return schema.FSDiffEntry{}, err
		}
	}
	if newHash != "" {
		newBytes, err = store.Get(newHash)
		if err != nil {
			return schema.FSDiffEntry{}, err
		}
	}

	if isBinaryPayload(oldBytes) || isBinaryPayload(newBytes) {
		oldLabel := "a/" + relPath
		newLabel := "b/" + relPath
		if status == schema.FSDiffAdded {
			oldLabel = "/dev/null"
		} else if status == schema.FSDiffDeleted {
			newLabel = "/dev/null"
		}
		return schema.FSDiffEntry{
			Path:        relPath,
			Status:      status,
			OldHash:     oldHash,
			NewHash:     newHash,
			UnifiedDiff: fmt.Sprintf("Binary files %s and %s differ\n", oldLabel, newLabel),
		}, nil
	}

	diffText, added, removed := ComputeUnifiedDiff(relPath, status, string(oldBytes), string(newBytes), 3)
	return schema.FSDiffEntry{
		Path:         relPath,
		Status:       status,
		OldHash:      oldHash,
		NewHash:      newHash,
		UnifiedDiff:  diffText,
		LinesAdded:   added,
		LinesRemoved: removed,
	}, nil
}
