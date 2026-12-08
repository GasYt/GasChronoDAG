# ChronoDAG Plugin for OpenAI Codex CLI

Automated TOML integration and transparent proxy recording wrapper for OpenAI Codex CLI (`~/.codex/config.toml`).

## One-Command Install

Idempotently merges `[mcp_servers.chronodag]` into `~/.codex/config.toml` (creating a `.bak` backup before editing):

```bash
chronodag install codex
```

To inspect without modifying disk:

```bash
chronodag install codex --dry-run --print
```

To roll back cleanly:

```bash
chronodag uninstall codex
```

## Transparent Recording Wrapper for Codex CLI

```bash
chronodag wrap -host codex -out codex-session.atrace -- codex "Fix JWT clock skew regression"
```
