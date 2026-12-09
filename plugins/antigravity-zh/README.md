# ChronoDAG 中文版插件（Google Antigravity）

由 `chronodag install antigravity -lang zh` 安装（v0.2.0）。

## 插件清单
- `plugin.json` — Antigravity 官方规范插件元数据（简体中文）
- `mcp_config.json` — 原生 stdio MCP 服务器（`chronodag_mcp` -> `chronodag mcp-serve`）
- `skills/chronodag/SKILL.md` — 中文版 8 工具时空调试与上下文编译技能
- `rules/AGENTS.md` — 中文版智能体诊断规则
- `assets/logo.svg` — 插件图标

> 说明：本安装器严格隔离在插件目录中，绝不修改 `~/.gemini/config/config.json`。

## 卸载方式
```bash
chronodag uninstall antigravity
```
