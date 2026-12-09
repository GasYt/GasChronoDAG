package installer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Install 按 Options 部署一个或多个宿主集成配置；支持 DryRun、PrintOnly、自动 .bak 备份与幂等更新。
func Install(opts Options) (*Report, error) {
	normHost, err := NormalizeHost(opts.Host)
	if err != nil {
		return nil, err
	}
	binPath, err := ResolveBinaryPath(opts.BinaryPath)
	if err != nil {
		return nil, err
	}

	hosts := []string{normHost}
	multiAll := false
	if normHost == HostAll {
		hosts = append([]string(nil), AllConcreteHosts...)
		multiAll = true
	}

	op := "install"
	if opts.PrintOnly {
		op = "print"
	}

	rep := &Report{
		Operation:  op,
		BinaryPath: binPath,
		DryRun:     opts.DryRun,
		PrintOnly:  opts.PrintOnly,
		Results:    make([]HostResult, 0, len(hosts)),
	}

	for _, h := range hosts {
		res, err := installSingleHost(h, binPath, opts, multiAll)
		if err != nil {
			return nil, err
		}
		rep.Results = append(rep.Results, res)
	}
	return rep, nil
}

// Uninstall 干净回滚并移除指定宿主（或全部宿主）中由 ChronoDAG 写入的配置与插件 Bundle，保留用户其他配置。
func Uninstall(opts Options) (*Report, error) {
	normHost, err := NormalizeHost(opts.Host)
	if err != nil {
		return nil, err
	}

	hosts := []string{normHost}
	multiAll := false
	if normHost == HostAll {
		hosts = append([]string(nil), AllConcreteHosts...)
		multiAll = true
	}

	rep := &Report{
		Operation: "uninstall",
		DryRun:    opts.DryRun,
		Results:   make([]HostResult, 0, len(hosts)),
	}

	for _, h := range hosts {
		res, err := uninstallSingleHost(h, opts, multiAll)
		if err != nil {
			return nil, err
		}
		rep.Results = append(rep.Results, res)
	}
	return rep, nil
}

func installSingleHost(host, binPath string, opts Options, multiAll bool) (HostResult, error) {
	target, err := resolveHostTarget(host, opts.ConfigDir, multiAll)
	if err != nil {
		return HostResult{}, err
	}

	switch host {
	case HostAntigravity:
		return installAntigravity(target, binPath, opts)
	case HostClaudeCode, HostClaudeDesktop, HostCursor, HostWindsurf, HostCline:
		return installJSONMCPHost(host, target, binPath, opts)
	case HostCodex:
		return installCodex(target, binPath, opts)
	case HostDeepSeek:
		return installDeepSeek(target, binPath, opts)
	case HostHermes, HostGeneric:
		return installGenericOrHermes(host, target, binPath, opts)
	default:
		return HostResult{}, fmt.Errorf("%w: %s", ErrUnknownHost, host)
	}
}

func uninstallSingleHost(host string, opts Options, multiAll bool) (HostResult, error) {
	target, err := resolveHostTarget(host, opts.ConfigDir, multiAll)
	if err != nil {
		return HostResult{}, err
	}

	switch host {
	case HostAntigravity:
		return uninstallBundleFiles(HostAntigravity, target, antigravityBundleRelativePaths(), opts.DryRun)
	case HostClaudeCode, HostClaudeDesktop, HostCursor, HostWindsurf, HostCline:
		return uninstallJSONMCPHost(host, target, opts.DryRun)
	case HostCodex:
		return uninstallCodex(target, opts.DryRun)
	case HostDeepSeek:
		return uninstallBundleFiles(HostDeepSeek, target, deepSeekBundleRelativePaths(), opts.DryRun)
	case HostHermes, HostGeneric:
		return uninstallBundleFiles(host, target, genericBundleRelativePaths(), opts.DryRun)
	default:
		return HostResult{}, fmt.Errorf("%w: %s", ErrUnknownHost, host)
	}
}

// ==================== Antigravity Plugin Bundle ====================

func antigravityBundleRelativePaths() []string {
	return []string{
		"plugin.json",
		"mcp_config.json",
		filepath.Join("skills", "chronodag", "SKILL.md"),
		filepath.Join("rules", "AGENTS.md"),
		filepath.Join("assets", "logo.svg"),
		"README.md",
	}
}

func buildAntigravityFiles(binPath, lang string) (map[string]string, error) {
	isZH := NormalizeLang(lang) == "zh"

	var pluginJSONObj map[string]any
	if isZH {
		pluginJSONObj = map[string]any{
			"name":        "chronodag",
			"displayName": "ChronoDAG 中文版",
			"version":     PluginVersion,
			"description": "面向 AI 智能体的确定性时空调试器、平行宇宙分叉引擎、KV-Cache X 光机（支持 Anthropic/OpenAI/Gemini/DeepSeek/vLLM）、ContextCC 上下文编译器与 O(log N) 因果二分归因工具。",
			"logo":        "assets/logo.svg",
			"suggestedPrompts": []string{
				"用 ChronoDAG 分析 kv-cache-avalanche.atrace 在 DeepSeek 与 Anthropic 下的缓存击穿原因",
				"用 ContextCC -O3 编译 infinite-test-loop.atrace 并汇总 Token 削减与省费比例",
				"对 auth-jwt-regression.atrace 运行因果二分，定位引发回归的罪魁祸首步骤与毒上下文",
			},
			"author": map[string]string{
				"name": "GasYt",
				"url":  "https://github.com/gaoyitao403-hub/GasChronoDAG",
			},
			"homepage": "https://gaoyitao403-hub.github.io/GasChronoDAG/",
			"repository": map[string]string{
				"type": "git",
				"url":  "https://github.com/gaoyitao403-hub/GasChronoDAG.git",
			},
		}
	} else {
		pluginJSONObj = map[string]any{
			"name":        "chronodag",
			"displayName": "ChronoDAG",
			"version":     PluginVersion,
			"description": "Deterministic time-travel debugger, counterfactual multiverse engine, KV-Cache X-Ray (Anthropic/OpenAI/Gemini/DeepSeek/vLLM), ContextCC compiler, and O(log N) Causal Bisect for AI agents.",
			"logo":        "assets/logo.svg",
			"suggestedPrompts": []string{
				"Audit KV-Cache prefix busts on kv-cache-avalanche.atrace across DeepSeek and Anthropic",
				"Compile infinite-test-loop.atrace with ContextCC -O3 and report token and cost savings",
				"Run Causal Bisect on auth-jwt-regression.atrace to isolate the root-cause step and poison block",
			},
			"author": map[string]string{
				"name": "GasYt",
				"url":  "https://github.com/gaoyitao403-hub/GasChronoDAG",
			},
			"homepage": "https://gaoyitao403-hub.github.io/GasChronoDAG/",
			"repository": map[string]string{
				"type": "git",
				"url":  "https://github.com/gaoyitao403-hub/GasChronoDAG.git",
			},
		}
	}
	pluginRaw, err := marshalPrettyJSON(pluginJSONObj)
	if err != nil {
		return nil, err
	}

	mcpConfigObj := map[string]any{
		"mcpServers": map[string]any{
			"chronodag_mcp": map[string]any{
				"command": binPath,
				"args":    []string{"mcp-serve"},
				"env": map[string]string{
					"CHRONODAG_LOG_LEVEL": "error",
				},
			},
		},
	}
	mcpRaw, err := marshalPrettyJSON(mcpConfigObj)
	if err != nil {
		return nil, err
	}

	skillMD := `---
name: chronodag
description: Time-travel debugger, KV-Cache X-Ray profiler, ContextCC compiler, and two-stage Causal Bisect engine for AI agent execution capsules (.atrace).
---

# ChronoDAG Skill

Use the ` + "`chronodag_mcp`" + ` MCP tools whenever investigating multi-step agent regressions, diagnosing KV-Cache prefix thrashing, optimizing prompt/context token cost, or comparing counterfactual execution branches.

## Available Native MCP Tools

1. **chronodag_xray**: Analyze KV-Cache hit rate, byte-level prefix bust offsets, wasted USD, and extra TTFT across ` + "`anthropic`" + `, ` + "`openai`" + `, ` + "`gemini`" + `, ` + "`deepseek`" + `, and ` + "`vllm`" + ` caching policies.
2. **chronodag_compile**: Run ContextCC (` + "`O0`" + `/` + "`O1`" + `/` + "`O2`" + `/` + "`O3`" + `) to hoist static prefixes, eliminate dead file reads, fold failed retry loops, and page out cold blocks.
3. **chronodag_bisect**: Execute Temporal Binary Search O(log N) + Context Delta Debugging (ddmin) + CRS ranking to pinpoint the exact fault-introducing step and minimal poison context block.
4. **chronodag_fork**: Fork a counterfactual parallel universe branch from any historical node with ` + "`prompt_edit`" + `, ` + "`tool_override`" + `, ` + "`model_switch`" + `, or ` + "`context_compile`" + ` mutations.
5. **chronodag_diff**: Compute Merkle filesystem line-level unified diffs between any two execution nodes or parallel branches.
6. **chronodag_inspect**: Inspect capsule metadata, branches, timelines, and node payloads.
7. **chronodag_snapshot**: Capture a deterministic SHA-256 Merkle tree snapshot of a workspace directory or diff two snapshots.
8. **chronodag_demo**: Emit the three official real-world incident ` + "`.atrace`" + ` capsules (` + "`auth-jwt-regression`" + `, ` + "`kv-cache-avalanche`" + `, ` + "`infinite-test-loop`" + `).
`

	rulesMD := `# ChronoDAG Agent Operating Rules

- When diagnosing a failing multi-step agent trajectory stored as a ` + "`.atrace`" + ` capsule, call ` + "`chronodag_bisect`" + ` first to locate the exact culprit step and minimal poison context block before proposing edits.
- When investigating high token spend or elevated TTFT, run ` + "`chronodag_xray`" + ` followed by ` + "`chronodag_compile`" + ` at ` + "`O1`" + ` and ` + "`O2`" + ` to quantify prefix stability gains.
- Never overwrite a user's ` + "`~/.gemini/config.json`" + `; manage ChronoDAG solely inside its isolated plugin bundle directory.
`

	if isZH {
		skillMD = `---
name: chronodag
description: 面向 AI 智能体 .atrace 时光胶囊的时空调试、KV-Cache 字节级击穿剖析、ContextCC 上下文编译优化与两阶段因果二分归因技能。
---

# ChronoDAG 时空调试与上下文编译技能（中文版）

当你需要排查多步 AI Agent 回归故障、诊断 KV Prefix-Cache 前缀缓存击穿、优化大模型上下文 Token 账单，或对比反事实平行宇宙分支时，优先调用 ` + "`chronodag_mcp`" + ` 提供的 8 个原生 MCP 工具，并始终使用清晰、准确的简体中文向用户汇报量化指标。

## 8 大原生 MCP 工具

1. **chronodag_xray**：按字节级分析 ` + "`.atrace`" + ` 胶囊在 ` + "`anthropic`" + `、` + "`openai`" + `、` + "`gemini`" + `、` + "`deepseek`" + `、` + "`vllm`" + ` 五大策略下的 KV-Cache 命中率、击穿偏移、浪费美元与额外 TTFT 延迟。
2. **chronodag_compile**：运行 ContextCC 编译器（` + "`O0`" + `/` + "`O1`" + `/` + "`O2`" + `/` + "`O3`" + `），执行静态前缀外提、死读取消除、失败重试循环折叠与冷页换出，输出压缩比与省费对比。
3. **chronodag_bisect**：运行时间二分 O(log N) + Zeller Delta Debugging（` + "`ddmin`" + `）+ CRS 因果责任评分，秒级锁定罪魁祸首步骤与最小毒上下文块。
4. **chronodag_fork**：从历史任意节点创建反事实平行宇宙分支（支持 ` + "`prompt_edit`" + `、` + "`tool_override`" + `、` + "`model_switch`" + `、` + "`context_compile`" + `）。
5. **chronodag_diff**：计算任意两个节点或分支之间的 Merkle 工作区文件树行级 Unified Diff。
6. **chronodag_inspect**：查看 ` + "`.atrace`" + ` 胶囊元信息、分支列表、单步 LLM/MCP 载荷或文件树。
7. **chronodag_snapshot**：对本地工作区目录拍摄 SHA-256 Merkle 快照，或对比两次快照差异。
8. **chronodag_demo**：一键生成 3 颗内置工程事故演示胶囊（` + "`auth-jwt-regression`" + `、` + "`kv-cache-avalanche`" + `、` + "`infinite-test-loop`" + `）。
`

		rulesMD = `# ChronoDAG 智能体诊断规范（中文版）

- 排查 ` + "`.atrace`" + ` 胶囊中的多步 Agent 失败轨迹时，先调用 ` + "`chronodag_bisect`" + ` 锁定罪魁祸首步骤与最小毒上下文块，再提出修复方案。
- 诊断 API 费用过高或 TTFT 延迟飙升时，先调用 ` + "`chronodag_xray`" + ` 查明字节级击穿原因，再运行 ` + "`chronodag_compile`" + `（` + "`O1`" + `/` + "`O2`" + `/` + "`O3`" + `）量化省费与命中率提升。
- 始终在独立插件目录内管理 ChronoDAG，绝不手改 ` + "`~/.gemini/config/config.json`" + `。
`
	}

	logoSVG := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 128 128" fill="none">
  <rect width="128" height="128" rx="24" fill="#0B0E14"/>
  <path d="M28 64H56M56 64L80 38H100M56 64L80 90H100" stroke="#38BDF8" stroke-width="6" stroke-linecap="round" stroke-linejoin="round"/>
  <circle cx="28" cy="64" r="10" fill="#22D3EE"/>
  <circle cx="56" cy="64" r="10" fill="#F59E0B"/>
  <circle cx="100" cy="38" r="10" fill="#10B981"/>
  <circle cx="100" cy="90" r="10" fill="#EF4444"/>
</svg>
`

	readmeMD := fmt.Sprintf(`# ChronoDAG Plugin for Google Antigravity

Installed by `+"`chronodag install antigravity`"+` (v%s).

## Included Assets
- `+"`plugin.json`"+` — Plugin manifest
- `+"`mcp_config.json`"+` — Native stdio MCP server (`+"`chronodag_mcp`"+` -> `+"`%s mcp-serve`"+`)
- `+"`skills/chronodag/SKILL.md`"+` — Agent skill instructions
- `+"`rules/AGENTS.md`"+` — Diagnostic workflow rules
- `+"`assets/logo.svg`"+` — Plugin emblem

> Note: This installer never modifies `+"`~/.gemini/config/config.json`"+`.

## Uninstall
`+"```bash\nchronodag uninstall antigravity\n```\n", PluginVersion, binPath)

	if isZH {
		readmeMD = fmt.Sprintf(`# ChronoDAG 中文版插件（Google Antigravity）

由 `+"`chronodag install antigravity -lang zh`"+` 安装（v%s）。

## 插件清单
- `+"`plugin.json`"+` — Antigravity 官方规范插件元数据（简体中文）
- `+"`mcp_config.json`"+` — 原生 stdio MCP 服务器（`+"`chronodag_mcp`"+` -> `+"`%s mcp-serve`"+`）
- `+"`skills/chronodag/SKILL.md`"+` — 中文版 8 工具时空调试与上下文编译技能
- `+"`rules/AGENTS.md`"+` — 中文版智能体诊断规则
- `+"`assets/logo.svg`"+` — 插件图标

> 说明：本安装器严格隔离在插件目录中，绝不修改 `+"`~/.gemini/config/config.json`"+`。

## 卸载方式
`+"```bash\nchronodag uninstall antigravity\n```\n", PluginVersion, binPath)
	}

	return map[string]string{
		"plugin.json":                                    pluginRaw,
		"mcp_config.json":                                mcpRaw,
		filepath.Join("skills", "chronodag", "SKILL.md"): skillMD,
		filepath.Join("rules", "AGENTS.md"):              rulesMD,
		filepath.Join("assets", "logo.svg"):              logoSVG,
		"README.md":                                      readmeMD,
	}, nil
}

func installAntigravity(targetDir, binPath string, opts Options) (HostResult, error) {
	files, err := buildAntigravityFiles(binPath, opts.Lang)
	if err != nil {
		return HostResult{}, err
	}

	res := HostResult{
		Host:      HostAntigravity,
		Operation: opName(opts),
		DryRun:    opts.DryRun,
		TargetDir: targetDir,
		Snippet:   files["mcp_config.json"],
		Notes: []string{
			"Antigravity plugin bundle targets isolated plugins/chronodag/ directory (config.json is never modified).",
			"MCP server registered as 'chronodag_mcp' exposing 8 native ChronoDAG tools.",
		},
	}

	for _, rel := range antigravityBundleRelativePaths() {
		fullPath := filepath.Join(targetDir, rel)
		content := files[rel]
		ch, err := writeManagedFile(fullPath, content, false, opts)
		if err != nil {
			return HostResult{}, err
		}
		res.Changes = append(res.Changes, ch)
	}
	return res, nil
}

// ==================== JSON MCP Hosts (Claude Code / Desktop / Cursor / Windsurf / Cline) ====================

func installJSONMCPHost(host, targetFile, binPath string, opts Options) (HostResult, error) {
	entry := map[string]any{
		"command": binPath,
		"args":    []string{"mcp-serve"},
	}

	snippetObj := map[string]any{
		"mcpServers": map[string]any{
			"chronodag": entry,
		},
	}
	snippet, err := marshalPrettyJSON(snippetObj)
	if err != nil {
		return HostResult{}, err
	}

	res := HostResult{
		Host:      host,
		Operation: opName(opts),
		DryRun:    opts.DryRun,
		TargetDir: filepath.Dir(targetFile),
		Snippet:   snippet,
	}

	if opts.PrintOnly {
		res.Changes = append(res.Changes, FileChange{
			Path:    targetFile,
			Action:  "print",
			Content: snippet,
		})
		return res, nil
	}

	root := make(map[string]any)
	existed := false
	var origBytes []byte
	if raw, err := os.ReadFile(targetFile); err == nil {
		existed = true
		origBytes = raw
		if len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, &root); err != nil {
				return HostResult{}, fmt.Errorf("installer: parse existing JSON %s: %w", targetFile, err)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return HostResult{}, fmt.Errorf("installer: read %s: %w", targetFile, err)
	}

	servers, ok := root["mcpServers"].(map[string]any)
	if !ok || servers == nil {
		servers = make(map[string]any)
	}
	servers["chronodag"] = entry
	root["mcpServers"] = servers

	merged, err := marshalPrettyJSON(root)
	if err != nil {
		return HostResult{}, err
	}

	if existed && normalizeLF(string(origBytes)) == normalizeLF(merged) {
		res.Changes = append(res.Changes, FileChange{
			Path:   targetFile,
			Action: "unchanged",
		})
		return res, nil
	}

	ch, err := writeManagedFile(targetFile, merged, existed, opts)
	if err != nil {
		return HostResult{}, err
	}
	res.Changes = append(res.Changes, ch)
	return res, nil
}

func uninstallJSONMCPHost(host, targetFile string, dryRun bool) (HostResult, error) {
	res := HostResult{
		Host:      host,
		Operation: "uninstall",
		DryRun:    dryRun,
		TargetDir: filepath.Dir(targetFile),
	}

	raw, err := os.ReadFile(targetFile)
	if errors.Is(err, os.ErrNotExist) {
		res.Changes = append(res.Changes, FileChange{Path: targetFile, Action: "skip"})
		return res, nil
	}
	if err != nil {
		return HostResult{}, fmt.Errorf("installer: read %s: %w", targetFile, err)
	}

	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return HostResult{}, fmt.Errorf("installer: parse JSON %s: %w", targetFile, err)
	}
	servers, ok := root["mcpServers"].(map[string]any)
	if !ok || servers == nil {
		res.Changes = append(res.Changes, FileChange{Path: targetFile, Action: "unchanged"})
		return res, nil
	}
	if _, exists := servers["chronodag"]; !exists {
		res.Changes = append(res.Changes, FileChange{Path: targetFile, Action: "unchanged"})
		return res, nil
	}

	delete(servers, "chronodag")
	root["mcpServers"] = servers
	updated, err := marshalPrettyJSON(root)
	if err != nil {
		return HostResult{}, err
	}

	ch := FileChange{Path: targetFile, Action: "update", Content: updated}
	if !dryRun {
		bakPath, err := writeBackup(targetFile, raw)
		if err != nil {
			return HostResult{}, err
		}
		ch.BackupPath = bakPath
		if err := atomicWriteText(targetFile, updated); err != nil {
			return HostResult{}, err
		}
	}
	res.Changes = append(res.Changes, ch)
	return res, nil
}

// ==================== Codex TOML Host ====================

func installCodex(targetFile, binPath string, opts Options) (HostResult, error) {
	snippet := buildCodexTOMLBlock(binPath)
	res := HostResult{
		Host:      HostCodex,
		Operation: opName(opts),
		DryRun:    opts.DryRun,
		TargetDir: filepath.Dir(targetFile),
		Snippet:   snippet,
	}

	if opts.PrintOnly {
		res.Changes = append(res.Changes, FileChange{
			Path:    targetFile,
			Action:  "print",
			Content: snippet,
		})
		return res, nil
	}

	existed := false
	var origBytes []byte
	if raw, err := os.ReadFile(targetFile); err == nil {
		existed = true
		origBytes = raw
	} else if !errors.Is(err, os.ErrNotExist) {
		return HostResult{}, fmt.Errorf("installer: read %s: %w", targetFile, err)
	}

	merged := mergeCodexTOML(string(origBytes), binPath)
	if existed && normalizeLF(string(origBytes)) == normalizeLF(merged) {
		res.Changes = append(res.Changes, FileChange{
			Path:   targetFile,
			Action: "unchanged",
		})
		return res, nil
	}

	ch, err := writeManagedFile(targetFile, merged, existed, opts)
	if err != nil {
		return HostResult{}, err
	}
	res.Changes = append(res.Changes, ch)
	return res, nil
}

func uninstallCodex(targetFile string, dryRun bool) (HostResult, error) {
	res := HostResult{
		Host:      HostCodex,
		Operation: "uninstall",
		DryRun:    dryRun,
		TargetDir: filepath.Dir(targetFile),
	}

	raw, err := os.ReadFile(targetFile)
	if errors.Is(err, os.ErrNotExist) {
		res.Changes = append(res.Changes, FileChange{Path: targetFile, Action: "skip"})
		return res, nil
	}
	if err != nil {
		return HostResult{}, fmt.Errorf("installer: read %s: %w", targetFile, err)
	}

	cleaned, removed := removeCodexChronoDAGSection(string(raw))
	if !removed {
		res.Changes = append(res.Changes, FileChange{Path: targetFile, Action: "unchanged"})
		return res, nil
	}

	ch := FileChange{Path: targetFile, Action: "update", Content: cleaned}
	if !dryRun {
		bakPath, err := writeBackup(targetFile, raw)
		if err != nil {
			return HostResult{}, err
		}
		ch.BackupPath = bakPath
		if err := atomicWriteText(targetFile, cleaned); err != nil {
			return HostResult{}, err
		}
	}
	res.Changes = append(res.Changes, ch)
	return res, nil
}

// ==================== DeepSeek Transparent Proxy + Env Pack ====================

func deepSeekBundleRelativePaths() []string {
	return []string{
		"deepseek-env.json",
		"start-deepseek-proxy.ps1",
		"start-deepseek-proxy.sh",
		"README.md",
	}
}

func installDeepSeek(targetDir, binPath string, opts Options) (HostResult, error) {
	envConfigObj := map[string]any{
		"provider":          "deepseek",
		"upstreamURL":       "https://api.deepseek.com",
		"proxyListen":       "127.0.0.1:8787",
		"kvCachePolicy":     "deepseek",
		"kvBlockSizeTokens": 64,
		"env": map[string]string{
			"DEEPSEEK_BASE_URL":   "http://127.0.0.1:8787/v1",
			"OPENAI_BASE_URL":     "http://127.0.0.1:8787/v1",
			"CHRONODAG_PROXY_URL": "http://127.0.0.1:8787",
		},
		"mcpServers": map[string]any{
			"chronodag": map[string]any{
				"command": binPath,
				"args":    []string{"mcp-serve"},
			},
		},
	}
	envJSON, err := marshalPrettyJSON(envConfigObj)
	if err != nil {
		return HostResult{}, err
	}

	ps1 := fmt.Sprintf(`# ChronoDAG Transparent Recording Proxy for DeepSeek (64-token KV Context Caching)
$env:DEEPSEEK_BASE_URL = "http://127.0.0.1:8787/v1"
$env:OPENAI_BASE_URL   = "http://127.0.0.1:8787/v1"
$env:CHRONODAG_PROXY_URL = "http://127.0.0.1:8787"
& %q serve -mode record -listen 127.0.0.1:8787 -upstream https://api.deepseek.com -out deepseek-session.atrace
`, binPath)

	sh := fmt.Sprintf(`#!/usr/bin/env sh
# ChronoDAG Transparent Recording Proxy for DeepSeek (64-token KV Context Caching)
export DEEPSEEK_BASE_URL="http://127.0.0.1:8787/v1"
export OPENAI_BASE_URL="http://127.0.0.1:8787/v1"
export CHRONODAG_PROXY_URL="http://127.0.0.1:8787"
exec %q serve -mode record -listen 127.0.0.1:8787 -upstream https://api.deepseek.com -out deepseek-session.atrace
`, binPath)

	readme := fmt.Sprintf(`# ChronoDAG DeepSeek Integration

Supports DeepSeek Context Caching (64-token block alignment, 90%% cache-read discount at $0.028/1M tokens).

## Quick Wrap
`+"```bash\n%q wrap -host deepseek -out trace.atrace -- python your_deepseek_agent.py\n```\n\n"+`## Analyze KV-Cache with DeepSeek Policy
`+"```bash\n%q xray -backend deepseek trace.atrace\n%q compile -O2 -backend deepseek trace.atrace\n```\n", binPath, binPath, binPath)

	files := map[string]string{
		"deepseek-env.json":        envJSON,
		"start-deepseek-proxy.ps1": ps1,
		"start-deepseek-proxy.sh":  sh,
		"README.md":                readme,
	}

	res := HostResult{
		Host:      HostDeepSeek,
		Operation: opName(opts),
		DryRun:    opts.DryRun,
		TargetDir: targetDir,
		Snippet:   envJSON,
		Notes: []string{
			"Use 'chronodag wrap -host deepseek -- <cmd>' for one-line transparent recording.",
			"Use 'chronodag xray -backend deepseek <capsule.atrace>' for 64-token KV-Cache profiling.",
		},
	}

	for _, rel := range deepSeekBundleRelativePaths() {
		ch, err := writeManagedFile(filepath.Join(targetDir, rel), files[rel], false, opts)
		if err != nil {
			return HostResult{}, err
		}
		res.Changes = append(res.Changes, ch)
	}
	return res, nil
}

// ==================== Hermes / Generic 3-in-1 Template Pack ====================

func genericBundleRelativePaths() []string {
	return []string{
		"mcp.json",
		"mcp.toml",
		"proxy-env.sh",
		"proxy-env.ps1",
		"README.md",
	}
}

func installGenericOrHermes(host, targetDir, binPath string, opts Options) (HostResult, error) {
	mcpJSONObj := map[string]any{
		"mcpServers": map[string]any{
			"chronodag": map[string]any{
				"command": binPath,
				"args":    []string{"mcp-serve"},
			},
		},
	}
	mcpJSON, err := marshalPrettyJSON(mcpJSONObj)
	if err != nil {
		return HostResult{}, err
	}
	mcpTOML := buildCodexTOMLBlock(binPath)

	proxyEnvSH := fmt.Sprintf(`# ChronoDAG Universal Proxy Environment (%s)
export CHRONODAG_PROXY_URL="http://127.0.0.1:8787"
export OPENAI_BASE_URL="http://127.0.0.1:8787/v1"
export ANTHROPIC_BASE_URL="http://127.0.0.1:8787"
export DEEPSEEK_BASE_URL="http://127.0.0.1:8787/v1"
export GEMINI_API_BASE_URL="http://127.0.0.1:8787"
# Start proxy: %q serve -mode record -listen 127.0.0.1:8787 -upstream https://api.openai.com -out trace.atrace
`, host, binPath)

	proxyEnvPS1 := fmt.Sprintf(`# ChronoDAG Universal Proxy Environment (%s)
$env:CHRONODAG_PROXY_URL = "http://127.0.0.1:8787"
$env:OPENAI_BASE_URL     = "http://127.0.0.1:8787/v1"
$env:ANTHROPIC_BASE_URL  = "http://127.0.0.1:8787"
$env:DEEPSEEK_BASE_URL   = "http://127.0.0.1:8787/v1"
$env:GEMINI_API_BASE_URL = "http://127.0.0.1:8787"
# Start proxy: & %q serve -mode record -listen 127.0.0.1:8787 -upstream https://api.openai.com -out trace.atrace
`, host, binPath)

	readme := fmt.Sprintf(`# ChronoDAG 3-in-1 Integration Pack (%s)

This bundle provides drop-in configurations for MCP JSON hosts, MCP TOML hosts, and HTTP/SSE transparent proxy environments:
1. `+"`mcp.json`"+` — Standard MCP stdio server definition
2. `+"`mcp.toml`"+` — TOML MCP server section
3. `+"`proxy-env.sh` / `proxy-env.ps1`"+` — Multi-provider proxy environment exports
`, host)

	combinedSnippet := fmt.Sprintf("=== MCP JSON ===\n%s\n=== MCP TOML ===\n%s\n=== Proxy Env ===\n%s", mcpJSON, mcpTOML, proxyEnvSH)

	files := map[string]string{
		"mcp.json":      mcpJSON,
		"mcp.toml":      mcpTOML,
		"proxy-env.sh":  proxyEnvSH,
		"proxy-env.ps1": proxyEnvPS1,
		"README.md":     readme,
	}

	res := HostResult{
		Host:      host,
		Operation: opName(opts),
		DryRun:    opts.DryRun,
		TargetDir: targetDir,
		Snippet:   combinedSnippet,
	}

	for _, rel := range genericBundleRelativePaths() {
		ch, err := writeManagedFile(filepath.Join(targetDir, rel), files[rel], false, opts)
		if err != nil {
			return HostResult{}, err
		}
		res.Changes = append(res.Changes, ch)
	}
	return res, nil
}

// ==================== 共享文件安全写入、备份与干净卸载工具 ====================

func opName(opts Options) string {
	if opts.PrintOnly {
		return "print"
	}
	return "install"
}

func marshalPrettyJSON(v any) (string, error) {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", err
	}
	return string(raw) + "\n", nil
}

func normalizeLF(s string) string {
	return strings.ReplaceAll(s, "\r\n", "\n")
}

func writeManagedFile(fullPath, content string, createBackup bool, opts Options) (FileChange, error) {
	if opts.PrintOnly {
		return FileChange{Path: fullPath, Action: "print", Content: content}, nil
	}

	existed := false
	var origBytes []byte
	if raw, err := os.ReadFile(fullPath); err == nil {
		existed = true
		origBytes = raw
		if normalizeLF(string(raw)) == normalizeLF(content) {
			return FileChange{Path: fullPath, Action: "unchanged"}, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return FileChange{}, fmt.Errorf("installer: stat %s: %w", fullPath, err)
	}

	action := "create"
	if existed {
		action = "update"
	}
	ch := FileChange{Path: fullPath, Action: action, Content: content}

	if opts.DryRun {
		if existed && createBackup {
			ch.BackupPath = fullPath + ".bak"
		}
		return ch, nil
	}

	if existed && createBackup {
		bakPath, err := writeBackup(fullPath, origBytes)
		if err != nil {
			return FileChange{}, err
		}
		ch.BackupPath = bakPath
	}

	if err := atomicWriteText(fullPath, content); err != nil {
		return FileChange{}, err
	}
	return ch, nil
}

func uninstallBundleFiles(host, rootDir string, relPaths []string, dryRun bool) (HostResult, error) {
	res := HostResult{
		Host:      host,
		Operation: "uninstall",
		DryRun:    dryRun,
		TargetDir: rootDir,
	}

	for _, rel := range relPaths {
		fullPath := filepath.Join(rootDir, rel)
		if _, err := os.Stat(fullPath); errors.Is(err, os.ErrNotExist) {
			res.Changes = append(res.Changes, FileChange{Path: fullPath, Action: "skip"})
			continue
		} else if err != nil {
			return HostResult{}, err
		}
		if !dryRun {
			if err := os.Remove(fullPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return HostResult{}, fmt.Errorf("installer: remove %s: %w", fullPath, err)
			}
		}
		res.Changes = append(res.Changes, FileChange{Path: fullPath, Action: "delete"})
	}

	if !dryRun {
		// 仅清理变空的托管子目录与插件目录，绝不删除非空目录中的用户文件
		for _, sub := range []string{
			filepath.Join(rootDir, "skills", "chronodag"),
			filepath.Join(rootDir, "skills"),
			filepath.Join(rootDir, "rules"),
			filepath.Join(rootDir, "assets"),
			rootDir,
		} {
			removeIfEmpty(sub)
		}
	}

	return res, nil
}

func removeIfEmpty(dir string) {
	entries, err := os.ReadDir(dir)
	if err == nil && len(entries) == 0 {
		_ = os.Remove(dir)
	}
}

func writeBackup(targetPath string, raw []byte) (string, error) {
	bakPath := targetPath + ".bak"
	if err := atomicWriteText(bakPath, string(raw)); err != nil {
		return "", fmt.Errorf("installer: write backup %s: %w", bakPath, err)
	}
	return bakPath, nil
}

func atomicWriteText(destPath, content string) error {
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("installer: mkdir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".chronodag-inst-*")
	if err != nil {
		return fmt.Errorf("installer: create temp in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("installer: write temp %s: %w", destPath, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("installer: close temp %s: %w", destPath, err)
	}
	if err := os.Rename(tmpName, destPath); err != nil {
		_ = os.Remove(destPath)
		if err2 := os.Rename(tmpName, destPath); err2 != nil {
			_ = os.Remove(tmpName)
			return fmt.Errorf("installer: rename to %s: %w", destPath, err2)
		}
	}
	return nil
}
