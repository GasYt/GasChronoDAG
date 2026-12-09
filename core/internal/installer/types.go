// Package installer 实现 ChronoDAG v0.2.0 跨平台、跨宿主自动部署与卸载引擎，
// 支持 Antigravity、Claude Code、Claude Desktop、Codex、Cursor、Windsurf、Cline、
// DeepSeek、Hermes 与 Generic MCP 宿主的幂等配置合并、写前 .bak 备份、Dry-Run 预览与干净回滚。
package installer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// 支持的目标宿主标识符常量。
const (
	HostAntigravity   = "antigravity"
	HostClaudeCode    = "claude-code"
	HostClaudeDesktop = "claude-desktop"
	HostCodex         = "codex"
	HostCursor        = "cursor"
	HostWindsurf      = "windsurf"
	HostCline         = "cline"
	HostDeepSeek      = "deepseek"
	HostHermes        = "hermes"
	HostGeneric       = "generic"
	HostAll           = "all"
)

// PluginVersion 为当前生成的插件 Bundle 与配置契约版本。
const PluginVersion = "0.2.0"

// AllConcreteHosts 按规范顺序列出除 "all" 以外的全部具体宿主。
var AllConcreteHosts = []string{
	HostAntigravity,
	HostClaudeCode,
	HostClaudeDesktop,
	HostCodex,
	HostCursor,
	HostWindsurf,
	HostCline,
	HostDeepSeek,
	HostHermes,
	HostGeneric,
}

var (
	ErrUnknownHost   = errors.New("installer: unsupported target host")
	ErrInvalidBinary = errors.New("installer: unable to resolve chronodag binary path")
)

// Options 控制安装、卸载与配置打印行为。
type Options struct {
	Host       string // 目标宿主名称或 "all"
	Lang       string // 插件语言："en"（默认）或 "zh"（简体中文）
	BinaryPath string // chronodag 可执行文件绝对路径（为空时自动探测当前可执行文件）
	ConfigDir  string // 可选覆盖默认配置根目录（便于测试沙箱与自定义路径）
	DryRun     bool   // 为 true 时仅模拟计算变更计划，不写入或删除任何磁盘文件
	PrintOnly  bool   // 为 true 时仅输出配置模板与接入片段，不写入磁盘
}

// NormalizeLang 归一化插件语言标识，默认返回 "en"，支持 "zh" / "zh-cn" / "cn"。
func NormalizeLang(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "zh", "zh-cn", "zh_cn", "cn", "chinese":
		return "zh"
	default:
		return "en"
	}
}

// FileChange 描述单文件在安装/卸载过程中的执行计划或实际落盘结果。
type FileChange struct {
	Path       string `json:"path"`
	Action     string `json:"action"` // create | update | unchanged | delete | skip | print
	BackupPath string `json:"backupPath,omitempty"`
	Content    string `json:"content,omitempty"`
}

// HostResult 汇总单个宿主的安装或卸载结果与可打印片段。
type HostResult struct {
	Host      string       `json:"host"`
	Operation string       `json:"operation"` // install | uninstall | print
	DryRun    bool         `json:"dryRun"`
	TargetDir string       `json:"targetDir"`
	Changes   []FileChange `json:"changes"`
	Snippet   string       `json:"snippet,omitempty"`
	Notes     []string     `json:"notes,omitempty"`
}

// Report 汇总单次 Install / Uninstall 针对一个或多个宿主的完整报告。
type Report struct {
	Operation  string       `json:"operation"`
	BinaryPath string       `json:"binaryPath"`
	DryRun     bool         `json:"dryRun"`
	PrintOnly  bool         `json:"printOnly"`
	Results    []HostResult `json:"results"`
}

// NormalizeHost 归一化并校验宿主名称，返回标准名称或 ErrUnknownHost。
func NormalizeHost(raw string) (string, error) {
	h := strings.ToLower(strings.TrimSpace(raw))
	h = strings.ReplaceAll(h, "_", "-")
	switch h {
	case HostAntigravity, "agy":
		return HostAntigravity, nil
	case HostClaudeCode, "claude":
		return HostClaudeCode, nil
	case HostClaudeDesktop:
		return HostClaudeDesktop, nil
	case HostCodex, "openai-codex":
		return HostCodex, nil
	case HostCursor:
		return HostCursor, nil
	case HostWindsurf:
		return HostWindsurf, nil
	case HostCline, "roo", "roo-code":
		return HostCline, nil
	case HostDeepSeek:
		return HostDeepSeek, nil
	case HostHermes:
		return HostHermes, nil
	case HostGeneric, "mcp", "universal":
		return HostGeneric, nil
	case HostAll:
		return HostAll, nil
	default:
		return "", fmt.Errorf("%w: %q (supported: %s, all)", ErrUnknownHost, raw, strings.Join(AllConcreteHosts, ", "))
	}
}

// ResolveBinaryPath 解析 chronodag 二进制的绝对路径。
func ResolveBinaryPath(explicit string) (string, error) {
	if strings.TrimSpace(explicit) != "" {
		abs, err := filepath.Abs(strings.TrimSpace(explicit))
		if err != nil {
			return "", fmt.Errorf("%w: %v", ErrInvalidBinary, err)
		}
		return abs, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidBinary, err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		return resolved, nil
	}
	return filepath.Abs(exe)
}

// resolveHostBaseDir 计算指定宿主的根目录或目标配置文件路径。
// 当 multiAll=true 且用户指定了 opts.ConfigDir 时，自动按 <ConfigDir>/<host> 分隔，避免多宿主冲突。
func resolveHostTarget(host string, configDirOverride string, multiAll bool) (string, error) {
	if strings.TrimSpace(configDirOverride) != "" {
		base, err := filepath.Abs(strings.TrimSpace(configDirOverride))
		if err != nil {
			return "", err
		}
		if multiAll {
			base = filepath.Join(base, host)
		}
		switch host {
		case HostAntigravity:
			return base, nil
		case HostClaudeCode:
			return filepath.Join(base, "claude.json"), nil
		case HostClaudeDesktop:
			return filepath.Join(base, "claude_desktop_config.json"), nil
		case HostCodex:
			return filepath.Join(base, "config.toml"), nil
		case HostCursor:
			return filepath.Join(base, "mcp.json"), nil
		case HostWindsurf:
			return filepath.Join(base, "mcp_config.json"), nil
		case HostCline:
			return filepath.Join(base, "cline_mcp_settings.json"), nil
		case HostDeepSeek, HostHermes, HostGeneric:
			return base, nil
		}
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("installer: resolve user home dir: %w", err)
	}

	switch host {
	case HostAntigravity:
		return filepath.Join(home, ".gemini", "config", "plugins", "chronodag"), nil
	case HostClaudeCode:
		return filepath.Join(home, ".claude.json"), nil
	case HostClaudeDesktop:
		switch runtime.GOOS {
		case "darwin":
			return filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json"), nil
		case "windows":
			appData := os.Getenv("APPDATA")
			if appData == "" {
				appData = filepath.Join(home, "AppData", "Roaming")
			}
			return filepath.Join(appData, "Claude", "claude_desktop_config.json"), nil
		default:
			return filepath.Join(home, ".config", "Claude", "claude_desktop_config.json"), nil
		}
	case HostCodex:
		return filepath.Join(home, ".codex", "config.toml"), nil
	case HostCursor:
		return filepath.Join(home, ".cursor", "mcp.json"), nil
	case HostWindsurf:
		return filepath.Join(home, ".codeium", "windsurf", "mcp_config.json"), nil
	case HostCline:
		return filepath.Join(home, ".cline", "cline_mcp_settings.json"), nil
	case HostDeepSeek:
		return filepath.Join(home, ".chronodag", "integrations", "deepseek"), nil
	case HostHermes:
		return filepath.Join(home, ".chronodag", "integrations", "hermes"), nil
	case HostGeneric:
		return filepath.Join(home, ".chronodag", "integrations", "generic"), nil
	default:
		return "", fmt.Errorf("%w: %s", ErrUnknownHost, host)
	}
}
