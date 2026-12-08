# ChronoDAG Plugin for Google Antigravity

Official turnkey Antigravity plugin bundle exposing all **8 native ChronoDAG MCP tools** (`chronodag_mcp`), the `chronodag` debugging & KV-Cache optimization skill, and KV-Cache stability engineering rules.

## One-Command Install

```bash
chronodag install antigravity
```

This deploys the complete bundle cleanly to `~/.gemini/config/plugins/chronodag/` (never touching `~/.gemini/config/config.json`) with the exact absolute path to your `chronodag` binary.

To preview without writing:

```bash
chronodag install antigravity --dry-run --print
```

To uninstall cleanly:

```bash
chronodag uninstall antigravity
```

## Bundle Contents

- `plugin.json` — Official Antigravity plugin manifest (v0.2.0)
- `mcp_config.json` — Registers `chronodag_mcp` (`chronodag mcp-serve`)
- `skills/chronodag/SKILL.md` — Interactive debugging, ContextCC, and Causal Bisect workflow skill
- `rules/AGENTS.md` — Always-on KV-Cache prefix stability guardrails
- `assets/logo.svg` — High-contrast dual-theme vector icon
