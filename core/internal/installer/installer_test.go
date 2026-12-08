package installer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallAllDryRunAndPrintZeroDiskWrites(t *testing.T) {
	tmp := t.TempDir()
	fakeBin := filepath.Join(tmp, "bin", "chronodag.exe")

	// 1. --dry-run 不得写入任何文件
	dryRep, err := Install(Options{
		Host:       HostAll,
		BinaryPath: fakeBin,
		ConfigDir:  filepath.Join(tmp, "dry-root"),
		DryRun:     true,
	})
	if err != nil {
		t.Fatalf("Install all --dry-run failed: %v", err)
	}
	if len(dryRep.Results) != len(AllConcreteHosts) {
		t.Fatalf("expected %d host results, got %d", len(AllConcreteHosts), len(dryRep.Results))
	}
	if _, err := os.Stat(filepath.Join(tmp, "dry-root")); !os.IsNotExist(err) {
		t.Fatalf("dry-run must not create any directory on disk")
	}

	// 2. --print 不得写入任何文件且应包含有效片段
	printRep, err := Install(Options{
		Host:       HostAll,
		BinaryPath: fakeBin,
		ConfigDir:  filepath.Join(tmp, "print-root"),
		PrintOnly:  true,
	})
	if err != nil {
		t.Fatalf("Install all --print failed: %v", err)
	}
	for _, r := range printRep.Results {
		if strings.TrimSpace(r.Snippet) == "" {
			t.Fatalf("host %s returned empty print snippet", r.Host)
		}
	}
	if _, err := os.Stat(filepath.Join(tmp, "print-root")); !os.IsNotExist(err) {
		t.Fatalf("print-only must not create any directory on disk")
	}
}

func TestInstallAllIdempotentAndUninstallCleanRollback(t *testing.T) {
	root := t.TempDir()
	fakeBin := filepath.Join(root, "chronodag.exe")

	// 预先放置模拟用户已有配置（JSON / TOML / Antigravity 相邻 config.json）验证合并保留、.bak 备份与不碰 config.json
	agyParentConfig := filepath.Join(root, "config.json")
	origAgyConfig := `{"doNotTouch": true}`
	if err := os.WriteFile(agyParentConfig, []byte(origAgyConfig), 0o644); err != nil {
		t.Fatalf("write fake config.json: %v", err)
	}

	// 预置用户已有的 claude-code / cursor JSON 配置
	for host, fileName := range map[string]string{
		HostClaudeCode:    "claude.json",
		HostClaudeDesktop: "claude_desktop_config.json",
		HostCursor:        "mcp.json",
		HostWindsurf:      "mcp_config.json",
		HostCline:         "cline_mcp_settings.json",
	} {
		dir := filepath.Join(root, host)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		existing := `{"theme":"dark","mcpServers":{"github":{"command":"npx","args":["-y","@modelcontextprotocol/server-github"]}}}`
		if err := os.WriteFile(filepath.Join(dir, fileName), []byte(existing), 0o644); err != nil {
			t.Fatalf("write existing %s: %v", host, err)
		}
	}

	// 预置用户已有的 codex config.toml
	codexDir := filepath.Join(root, HostCodex)
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		t.Fatalf("mkdir codex: %v", err)
	}
	origCodexTOML := "# User global settings\nmodel = \"o3\"\n\n[mcp_servers.github]\ncommand = \"npx\"\nargs = [\"-y\", \"server-github\"]\n"
	codexPath := filepath.Join(codexDir, "config.toml")
	if err := os.WriteFile(codexPath, []byte(origCodexTOML), 0o644); err != nil {
		t.Fatalf("write existing codex config.toml: %v", err)
	}

	// 第一轮安装：Install all
	rep1, err := Install(Options{
		Host:       HostAll,
		BinaryPath: fakeBin,
		ConfigDir:  root,
	})
	if err != nil {
		t.Fatalf("Install all #1 failed: %v", err)
	}
	if len(rep1.Results) != len(AllConcreteHosts) {
		t.Fatalf("expected %d results, got %d", len(AllConcreteHosts), len(rep1.Results))
	}

	// 校验 config.json 完全未被修改
	gotAgyCfg, _ := os.ReadFile(agyParentConfig)
	if string(gotAgyCfg) != origAgyConfig {
		t.Fatalf("installer must never modify config.json")
	}

	// 校验 Antigravity 6 个规范 Bundle 文件及 chronodag_mcp 名称
	agyDir := filepath.Join(root, HostAntigravity)
	for _, rel := range antigravityBundleRelativePaths() {
		if _, err := os.Stat(filepath.Join(agyDir, rel)); err != nil {
			t.Fatalf("missing antigravity bundle file %s: %v", rel, err)
		}
	}
	agyMCPRaw, err := os.ReadFile(filepath.Join(agyDir, "mcp_config.json"))
	if err != nil {
		t.Fatalf("read antigravity mcp_config.json: %v", err)
	}
	var agyMCP map[string]map[string]any
	if err := json.Unmarshal(agyMCPRaw, &agyMCP); err != nil {
		t.Fatalf("parse antigravity mcp_config.json: %v", err)
	}
	if _, ok := agyMCP["mcpServers"]["chronodag_mcp"]; !ok {
		t.Fatalf("expected antigravity server named chronodag_mcp, got %+v", agyMCP)
	}

	// 校验 JSON 宿主保留已有 github server、写入 chronodag server 且产生 .bak 备份
	cursorFile := filepath.Join(root, HostCursor, "mcp.json")
	if _, err := os.Stat(cursorFile + ".bak"); err != nil {
		t.Fatalf("expected .bak backup for cursor mcp.json: %v", err)
	}
	cursorRaw, _ := os.ReadFile(cursorFile)
	var cursorObj map[string]any
	if err := json.Unmarshal(cursorRaw, &cursorObj); err != nil {
		t.Fatalf("parse cursor mcp.json: %v", err)
	}
	if cursorObj["theme"] != "dark" {
		t.Fatalf("existing top-level JSON key 'theme' was lost")
	}
	servers := cursorObj["mcpServers"].(map[string]any)
	if _, hasGH := servers["github"]; !hasGH {
		t.Fatalf("existing mcpServers.github was lost")
	}
	if _, hasCD := servers["chronodag"]; !hasCD {
		t.Fatalf("mcpServers.chronodag was not added")
	}

	// 校验 Codex config.toml 保留原配置、产生 .bak 并含合法转义后的 [mcp_servers.chronodag]
	if _, err := os.Stat(codexPath + ".bak"); err != nil {
		t.Fatalf("expected .bak backup for codex config.toml: %v", err)
	}
	codexMerged, _ := os.ReadFile(codexPath)
	codexText := string(codexMerged)
	if !strings.Contains(codexText, `model = "o3"`) || !strings.Contains(codexText, "[mcp_servers.github]") || !strings.Contains(codexText, "[mcp_servers.chronodag]") {
		t.Fatalf("unexpected merged codex config.toml:\n%s", codexText)
	}

	// 校验 DeepSeek 生成启动脚本与 DEEPSEEK_BASE_URL
	dsEnv, err := os.ReadFile(filepath.Join(root, HostDeepSeek, "deepseek-env.json"))
	if err != nil || !strings.Contains(string(dsEnv), "DEEPSEEK_BASE_URL") {
		t.Fatalf("expected deepseek-env.json with DEEPSEEK_BASE_URL, err=%v", err)
	}

	// 校验 Hermes / Generic 三合一模板
	for _, h := range []string{HostHermes, HostGeneric} {
		for _, f := range []string{"mcp.json", "mcp.toml", "proxy-env.sh", "proxy-env.ps1"} {
			if _, err := os.Stat(filepath.Join(root, h, f)); err != nil {
				t.Fatalf("missing %s template %s: %v", h, f, err)
			}
		}
	}

	// 第二轮重复安装：必须 100% 幂等（全部文件 Action == "unchanged"）
	rep2, err := Install(Options{
		Host:       HostAll,
		BinaryPath: fakeBin,
		ConfigDir:  root,
	})
	if err != nil {
		t.Fatalf("Install all #2 (idempotent) failed: %v", err)
	}
	for _, hr := range rep2.Results {
		for _, ch := range hr.Changes {
			if ch.Action != "unchanged" {
				t.Fatalf("expected idempotent re-install action 'unchanged' for %s (%s), got %q", hr.Host, ch.Path, ch.Action)
			}
		}
	}

	// 第三轮卸载：Uninstall all，验证精准移除 ChronoDAG 项同时完好保留用户已有配置
	unRep, err := Uninstall(Options{
		Host:      HostAll,
		ConfigDir: root,
	})
	if err != nil {
		t.Fatalf("Uninstall all failed: %v", err)
	}
	if len(unRep.Results) != len(AllConcreteHosts) {
		t.Fatalf("expected %d uninstall results, got %d", len(AllConcreteHosts), len(unRep.Results))
	}

	// Antigravity 插件目录已清空删除
	if _, err := os.Stat(filepath.Join(agyDir, "plugin.json")); !os.IsNotExist(err) {
		t.Fatalf("expected antigravity plugin.json to be removed on uninstall")
	}

	// Cursor mcp.json 中 chronodag 已移除但 github 与 theme 完好保留
	cursorAfterRaw, _ := os.ReadFile(cursorFile)
	var cursorAfter map[string]any
	if err := json.Unmarshal(cursorAfterRaw, &cursorAfter); err != nil {
		t.Fatalf("parse cursor mcp.json after uninstall: %v", err)
	}
	serversAfter := cursorAfter["mcpServers"].(map[string]any)
	if _, hasCD := serversAfter["chronodag"]; hasCD {
		t.Fatalf("expected chronodag removed from cursor mcp.json")
	}
	if _, hasGH := serversAfter["github"]; !hasGH {
		t.Fatalf("expected existing github preserved in cursor mcp.json after uninstall")
	}

	// Codex config.toml 中 [mcp_servers.chronodag] 已移除但原有 model 与 github 完好保留
	codexAfterRaw, _ := os.ReadFile(codexPath)
	codexAfter := string(codexAfterRaw)
	if strings.Contains(codexAfter, "[mcp_servers.chronodag]") {
		t.Fatalf("expected [mcp_servers.chronodag] removed from codex config.toml:\n%s", codexAfter)
	}
	if !strings.Contains(codexAfter, `model = "o3"`) || !strings.Contains(codexAfter, "[mcp_servers.github]") {
		t.Fatalf("expected existing codex settings preserved after uninstall:\n%s", codexAfter)
	}
}
