package merkle

import (
	"fmt"
	"strings"

	"github.com/chronodag/chronodag/pkg/schema"
)

type diffOpKind byte

const (
	opEqual  diffOpKind = ' '
	opDelete diffOpKind = '-'
	opInsert diffOpKind = '+'
)

type diffOp struct {
	kind diffOpKind
	line string
}

func splitLinesNormalized(text string) []string {
	if text == "" {
		return nil
	}
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	normalized = strings.TrimSuffix(normalized, "\n")
	if normalized == "" {
		return []string{""}
	}
	return strings.Split(normalized, "\n")
}

// ComputeUnifiedDiff 生成标准 Git 风格行级 Unified Diff 文本，并统计新增行数与删除行数。
func ComputeUnifiedDiff(relPath, status, oldText, newText string, contextLines int) (string, int, int) {
	if contextLines < 0 {
		contextLines = 3
	}
	oldLines := splitLinesNormalized(oldText)
	newLines := splitLinesNormalized(newText)

	ops := computeLineEditScript(oldLines, newLines)

	added := 0
	removed := 0
	hasChange := false
	for _, op := range ops {
		switch op.kind {
		case opInsert:
			added++
			hasChange = true
		case opDelete:
			removed++
			hasChange = true
		}
	}
	if !hasChange {
		return "", 0, 0
	}

	oldHeader := "a/" + relPath
	newHeader := "b/" + relPath
	if status == schema.FSDiffAdded {
		oldHeader = "/dev/null"
	} else if status == schema.FSDiffDeleted {
		newHeader = "/dev/null"
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "--- %s\n+++ %s\n", oldHeader, newHeader)

	// 为每个 op 计算在旧文件与新文件中的 1-based 行号位置
	type indexedOp struct {
		op      diffOp
		oldLine int // 1-based
		newLine int // 1-based
	}
	indexed := make([]indexedOp, len(ops))
	oPos, nPos := 1, 1
	for i, op := range ops {
		indexed[i] = indexedOp{op: op, oldLine: oPos, newLine: nPos}
		switch op.kind {
		case opEqual:
			oPos++
			nPos++
		case opDelete:
			oPos++
		case opInsert:
			nPos++
		}
	}

	// 识别变更区间并按 contextLines 聚类为 Hunk
	type span struct {
		start int
		end   int // exclusive
	}
	var hunks []span
	for i := 0; i < len(indexed); i++ {
		if indexed[i].op.kind == opEqual {
			continue
		}
		j := i + 1
		for j < len(indexed) && indexed[j].op.kind != opEqual {
			j++
		}
		hStart := i - contextLines
		if hStart < 0 {
			hStart = 0
		}
		hEnd := j + contextLines
		if hEnd > len(indexed) {
			hEnd = len(indexed)
		}
		if len(hunks) > 0 && hStart <= hunks[len(hunks)-1].end {
			hunks[len(hunks)-1].end = hEnd
		} else {
			hunks = append(hunks, span{start: hStart, end: hEnd})
		}
		i = j - 1
	}

	for _, h := range hunks {
		slice := indexed[h.start:h.end]
		oldCount, newCount := 0, 0
		for _, item := range slice {
			if item.op.kind == opEqual || item.op.kind == opDelete {
				oldCount++
			}
			if item.op.kind == opEqual || item.op.kind == opInsert {
				newCount++
			}
		}
		oldStart := slice[0].oldLine
		newStart := slice[0].newLine
		if oldCount == 0 {
			oldStart = slice[0].oldLine - 1
			if oldStart < 0 {
				oldStart = 0
			}
		}
		if newCount == 0 {
			newStart = slice[0].newLine - 1
			if newStart < 0 {
				newStart = 0
			}
		}

		fmt.Fprintf(&sb, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		for _, item := range slice {
			sb.WriteByte(byte(item.op.kind))
			sb.WriteString(item.op.line)
			sb.WriteByte('\n')
		}
	}

	return sb.String(), added, removed
}

func computeLineEditScript(oldLines, newLines []string) []diffOp {
	m, n := len(oldLines), len(newLines)
	if m == 0 && n == 0 {
		return nil
	}
	if m == 0 {
		out := make([]diffOp, n)
		for j, line := range newLines {
			out[j] = diffOp{kind: opInsert, line: line}
		}
		return out
	}
	if n == 0 {
		out := make([]diffOp, m)
		for i, line := range oldLines {
			out[i] = diffOp{kind: opDelete, line: line}
		}
		return out
	}

	// 快速剥离公共前缀与公共后缀，将中间 DP 矩阵降至仅包含变动核心区
	prefix := 0
	for prefix < m && prefix < n && oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	suffix := 0
	for (m-1-suffix) >= prefix && (n-1-suffix) >= prefix && oldLines[m-1-suffix] == newLines[n-1-suffix] {
		suffix++
	}

	out := make([]diffOp, 0, m+n)
	for i := 0; i < prefix; i++ {
		out = append(out, diffOp{kind: opEqual, line: oldLines[i]})
	}

	midOld := oldLines[prefix : m-suffix]
	midNew := newLines[prefix : n-suffix]
	out = append(out, lcsMiddleOps(midOld, midNew)...)

	for i := m - suffix; i < m; i++ {
		out = append(out, diffOp{kind: opEqual, line: oldLines[i]})
	}
	return out
}

func lcsMiddleOps(a, b []string) []diffOp {
	m, n := len(a), len(b)
	if m == 0 {
		ops := make([]diffOp, n)
		for j := 0; j < n; j++ {
			ops[j] = diffOp{kind: opInsert, line: b[j]}
		}
		return ops
	}
	if n == 0 {
		ops := make([]diffOp, m)
		for i := 0; i < m; i++ {
			ops[i] = diffOp{kind: opDelete, line: a[i]}
		}
		return ops
	}

	// 防止超大规模全异文件引起二次内存膨胀的安全阈值保护
	if m*n > 4_000_000 {
		ops := make([]diffOp, 0, m+n)
		for _, line := range a {
			ops = append(ops, diffOp{kind: opDelete, line: line})
		}
		for _, line := range b {
			ops = append(ops, diffOp{kind: opInsert, line: line})
		}
		return ops
	}

	cols := n + 1
	dp := make([]int, (m+1)*cols)
	for i := m - 1; i >= 0; i-- {
		rowOffset := i * cols
		nextRowOffset := (i + 1) * cols
		for j := n - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[rowOffset+j] = dp[nextRowOffset+j+1] + 1
			} else {
				down := dp[nextRowOffset+j]
				right := dp[rowOffset+j+1]
				if down >= right {
					dp[rowOffset+j] = down
				} else {
					dp[rowOffset+j] = right
				}
			}
		}
	}

	ops := make([]diffOp, 0, m+n)
	i, j := 0, 0
	for i < m && j < n {
		if a[i] == b[j] {
			ops = append(ops, diffOp{kind: opEqual, line: a[i]})
			i++
			j++
		} else if dp[(i+1)*cols+j] >= dp[i*cols+j+1] {
			ops = append(ops, diffOp{kind: opDelete, line: a[i]})
			i++
		} else {
			ops = append(ops, diffOp{kind: opInsert, line: b[j]})
			j++
		}
	}
	for i < m {
		ops = append(ops, diffOp{kind: opDelete, line: a[i]})
		i++
	}
	for j < n {
		ops = append(ops, diffOp{kind: opInsert, line: b[j]})
		j++
	}
	return ops
}
