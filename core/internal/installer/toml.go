package installer

import (
	"fmt"
	"strings"
)

const codexManagedComment = "# Managed by ChronoDAG installer (chronodag install codex)"

// quoteTOMLString 将任意字符串（含 Windows 反斜杠路径）安全转义为合法 TOML 基本字符串字面量。
func quoteTOMLString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 4)
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// buildCodexTOMLBlock 生成规范的 Codex [mcp_servers.chronodag] TOML 配置块。
func buildCodexTOMLBlock(binaryPath string) string {
	return fmt.Sprintf(
		"%s\n[mcp_servers.chronodag]\ncommand = %s\nargs = [\"mcp-serve\"]\n",
		codexManagedComment,
		quoteTOMLString(binaryPath),
	)
}

func parseTOMLSectionHeader(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "[") {
		return "", false
	}
	// 去除行尾注释
	if idx := strings.IndexByte(trimmed, '#'); idx >= 0 {
		trimmed = strings.TrimSpace(trimmed[:idx])
	}
	if strings.HasPrefix(trimmed, "[[") && strings.HasSuffix(trimmed, "]]") && len(trimmed) > 4 {
		return strings.TrimSpace(trimmed[2 : len(trimmed)-2]), true
	}
	if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") && len(trimmed) > 2 {
		return strings.TrimSpace(trimmed[1 : len(trimmed)-1]), true
	}
	return "", false
}

func isChronoDAGCodexSection(header string) bool {
	norm := strings.ToLower(strings.TrimSpace(header))
	return norm == "mcp_servers.chronodag" || strings.HasPrefix(norm, "mcp_servers.chronodag.")
}

// removeCodexChronoDAGSection 从 TOML 文本中精准移除 [mcp_servers.chronodag] 及其子段，
// 完整保留原文件其余所有配置段、顶层键与注释。
func removeCodexChronoDAGSection(existing string) (string, bool) {
	if strings.TrimSpace(existing) == "" {
		return "", false
	}
	normalized := strings.ReplaceAll(existing, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	// 去除末尾因 Split 产生的尾部空元素，写回时统一补 1 个换行
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}

	out := make([]string, 0, len(lines))
	skipping := false
	removed := false

	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)

		if header, ok := parseTOMLSectionHeader(line); ok {
			if isChronoDAGCodexSection(header) {
				skipping = true
				removed = true
				// 若紧邻上一行是 ChronoDAG 托管注释，一并清理避免残余孤立注释
				if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == codexManagedComment {
					out = out[:len(out)-1]
				}
				continue
			}
			skipping = false
		}

		if skipping {
			continue
		}
		if trimmed == codexManagedComment {
			removed = true
			continue
		}
		out = append(out, line)
	}

	// 压缩尾部多余空行
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	if len(out) == 0 {
		return "", removed
	}
	return strings.Join(out, "\n") + "\n", removed
}

// mergeCodexTOML 幂等地在现有 TOML 文本中合并/更新 [mcp_servers.chronodag] 段。
func mergeCodexTOML(existing string, binaryPath string) string {
	cleaned, _ := removeCodexChronoDAGSection(existing)
	block := buildCodexTOMLBlock(binaryPath)
	if strings.TrimSpace(cleaned) == "" {
		return block
	}
	return strings.TrimRight(cleaned, "\n") + "\n\n" + block
}
