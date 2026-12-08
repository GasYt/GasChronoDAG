# ChronoDAG Plugin for Claude Code

Turnkey Claude Code plugin and MCP server configuration providing native access to all 8 ChronoDAG tools (`chronodag_xray`, `chronodag_compile`, `chronodag_bisect`, `chronodag_fork`, `chronodag_diff`, `chronodag_inspect`, `chronodag_snapshot`, `chronodag_demo`).

## One-Command Install

```bash
chronodag install claude-code
```

Or register directly with Claude Code CLI:

```bash
claude mcp add chronodag -- chronodag mcp-serve
```

## Transparent Recording Wrapper for Claude Code

Capture a self-verifying `.atrace` capsule (Anthropic HTTP/SSE + Merkle CoW workspace) while running Claude Code:

```bash
chronodag wrap -host claude -out claude-session.atrace -- claude
```
