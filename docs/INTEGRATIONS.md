# ChronoDAG Universal Plugin, MCP & Multi-SDK Integration Guide

**Repository**: [`https://github.com/gaoyitao403-hub/GasChronoDAG`](https://github.com/gaoyitao403-hub/GasChronoDAG)  
**Live Zero-Backend Studio**: [`https://gaoyitao403-hub.github.io/GasChronoDAG/`](https://gaoyitao403-hub.github.io/GasChronoDAG/)

ChronoDAG v0.2.0 ships as a **universal, drop-in debugging & KV-Cache optimization layer** for every major autonomous coding IDE, CLI agent, MCP host, and JS/TS or Python agent runtime.

---

## 1. One-Command Cross-Host Auto-Installer (`chronodag install`)

The native `chronodag` binary includes an idempotent cross-platform installer (`core/internal/installer/`) that backs up existing configs (`.bak`), preserves comments/existing servers, and supports clean rollback via `chronodag uninstall <host>`.

```bash
# Preview changes across all 10 supported hosts without writing disk:
chronodag install all --dry-run --print

# Deploy to your specific host(s):
chronodag install antigravity
chronodag install claude-code
chronodag install claude-desktop
chronodag install codex
chronodag install cursor
chronodag install windsurf
chronodag install cline
chronodag install deepseek
chronodag install hermes
chronodag install generic

# Override binary path or target directory (useful for CI/containers):
chronodag install antigravity --binary /usr/local/bin/chronodag --config-dir /custom/plugins

# Clean rollback:
chronodag uninstall codex
```

### Supported Host Matrix

| Host / Ecosystem | Install Command | Integration Mechanism | Config Target / Output | Turnkey Bundle |
| :--- | :--- | :--- | :--- | :--- |
| **Google Antigravity** | `chronodag install antigravity` | Full Plugin Bundle (`chronodag_mcp` + Skill + Rules + Logo; never edits `config.json`) | `~/.gemini/config/plugins/chronodag/` | [`plugins/antigravity/`](../plugins/antigravity/) |
| **Claude Code** | `chronodag install claude-code` | Idempotent JSON MCP merge + `chronodag wrap -host claude` | `~/.claude.json` / `.mcp.json` | [`plugins/claude-code/`](../plugins/claude-code/) |
| **OpenAI Codex CLI** | `chronodag install codex` | Comment-preserving TOML `[mcp_servers.chronodag]` merge + `.bak` | `~/.codex/config.toml` | [`plugins/codex/`](../plugins/codex/) |
| **Claude Desktop** | `chronodag install claude-desktop` | Idempotent JSON `mcpServers.chronodag` merge + `.bak` | `claude_desktop_config.json` | [`plugins/universal-mcp/`](../plugins/universal-mcp/) |
| **Cursor** | `chronodag install cursor` | Idempotent JSON `mcpServers.chronodag` merge + `.bak` | `~/.cursor/mcp.json` | [`plugins/universal-mcp/`](../plugins/universal-mcp/) |
| **Windsurf** | `chronodag install windsurf` | Idempotent JSON `mcpServers.chronodag` merge + `.bak` | `~/.codeium/windsurf/mcp_config.json` | [`plugins/universal-mcp/`](../plugins/universal-mcp/) |
| **Cline / Roo Code** | `chronodag install cline` | Idempotent JSON `mcpServers.chronodag` merge + `.bak` | `cline_mcp_settings.json` | [`plugins/universal-mcp/`](../plugins/universal-mcp/) |
| **DeepSeek Agents** | `chronodag install deepseek` | Transparent proxy launcher + `DEEPSEEK_BASE_URL` + 64-tok 90% KV policy | Proxy `.sh`/`.ps1` + env template | [`plugins/universal-mcp/deepseek-proxy.env.sh`](../plugins/universal-mcp/deepseek-proxy.env.sh) |
| **Hermes / OpenHands** | `chronodag install hermes` | 3-in-1 MCP JSON + TOML + Proxy Env bundle | Stdout / `--config-dir` | [`plugins/universal-mcp/`](../plugins/universal-mcp/) |
| **Generic MCP Host** | `chronodag install generic` | Standard MCP 2024-11-05 / 2025-03-26 JSON/TOML/Env templates | Stdout / `--config-dir` | [`plugins/universal-mcp/`](../plugins/universal-mcp/) |

---

## 2. Native 8-Tool MCP Server (`chronodag mcp-serve`)

Running `chronodag mcp-serve` launches a pure-Go, zero-dependency, newline-delimited **JSON-RPC 2.0 stdio MCP server** compatible with MCP `2024-11-05` and `2025-03-26`. All diagnostic logging goes strictly to `stderr` so `stdout` remains 100% pure JSON-RPC frames.

### Exposed MCP Tools

1. **`chronodag_xray`**: Byte-exact KV-Cache Radix Prefix Tree analysis across `anthropic`, `openai`, `gemini`, `deepseek`, and `vllm`.
2. **`chronodag_compile`**: `ContextCC` (`-O0` / `-O1` / `-O2` / `-O3`) IR compilation returning token reduction, KV hit uplift, USD cost savings, TTFT speedup, diffs, and Def-Use IR graph.
3. **`chronodag_bisect`**: Two-stage Causal Bisect ($O(\log_2 N)$ Temporal Binary Search + Zeller `ddmin` + CRS ranking).
4. **`chronodag_fork`**: Counterfactual parallel-universe branching (`prompt_edit`, `tool_override`, `model_switch`, `context_compile`) with optional `.atrace` persistence.
5. **`chronodag_diff`**: Parallel-universe branch diff or subtree-pruning Merkle filesystem Unified Diff between any two nodes.
6. **`chronodag_inspect`**: Capsule metadata, branch topology, timeline summary, node payload inspection, and Merkle file tree listing.
7. **`chronodag_snapshot`**: Deterministic SHA-256 Merkle directory snapshot (and optional two-directory Unified Diff).
8. **`chronodag_demo`**: Emits the 3 canonical engineering incident `.atrace` capsules into `output_dir`.

### Exposed MCP Resources
- `chronodag://policies` — JSON table of all 5 KV-Cache backend policies (`anthropic`, `openai`, `gemini`, `deepseek`, `vllm`).
- `chronodag://capsules/catalog` — Metadata for the 3 built-in incident capsules.

---

## 3. DeepSeek (`deepseek-chat` & `deepseek-reasoner`) Integration

ChronoDAG models **DeepSeek Context Caching** natively:
- **Physical Alignment**: `64`-token blocks (`MinPrefixTokens = 64`), `4,096`-block capacity
- **Pricing**: `$0.28 / 1M` input tokens (`$0.028 / 1M` cached read — **90% discount**, zero write surcharge)

### CLI Transparent Wrapper

```bash
# Automatically routes DEEPSEEK_BASE_URL & OPENAI_BASE_URL -> local ChronoDAG proxy -> https://api.deepseek.com
chronodag wrap -host deepseek -out deepseek-run.atrace -- python your_deepseek_agent.py

# Audit KV-Cache busts & compile context under DeepSeek 64-token caching rules
chronodag xray -backend deepseek deepseek-run.atrace
chronodag compile -O1 -backend deepseek deepseek-run.atrace
```

### Python `DeepSeekAdapter`

```python
from chronodag import ChronoSession, DeepSeekAdapter

with ChronoSession("ds.atrace", mode="record", upstream_url="https://api.deepseek.com") as sess:
    ds = DeepSeekAdapter(sess)
    ans = ds.chat([{"role": "user", "content": "Audit our JWT verification middleware."}])
    reasoning = ds.reason([{"role": "user", "content": "Prove cache prefix invariance."}])
```

---

## 4. Universal Zero-Dependency JS/TS SDK (`@chronodag/sdk`)

Located at [`sdk/js/`](../sdk/js/) (`"dependencies": {}`, ESM + `types/index.d.ts`):

```ts
import {
  ChronoDAGClient,
  ChronoDAGProxySession,
  ChronoDAGMCPClient,
  ChronoDAGWasm,
  createFetchInterceptor,
} from "@chronodag/sdk";

// 1. Transparent fetch interception for OpenAI / Anthropic / Gemini / DeepSeek JS SDKs
const session = new ChronoDAGProxySession({
  capsulePath: "./trace.atrace",
  mode: "record",
  upstreamUrl: "https://api.deepseek.com",
});
await session.start();
const fetchProxy = createFetchInterceptor({ proxyUrl: session.proxyUrl, branch: "main" });
// Pass `fetchProxy` into `new OpenAI({ fetch: fetchProxy })` or `new Anthropic({ fetch: fetchProxy })`
await session.close();

// 2. Drive all 8 native MCP tools over stdio JSON-RPC 2.0
const mcp = new ChronoDAGMCPClient();
await mcp.connect();
const report = await mcp.xray({ capsule_path: "kv-cache-avalanche.atrace", backend: "deepseek" });
await mcp.close();

// 3. Offline WASM execution in Node.js or Browser (zero backend server)
const wasm = await ChronoDAGWasm.load();
const cap = await wasm.loadCapsuleFile("auth-jwt-regression.atrace");
const bisect = wasm.runCausalBisect(String(cap.id), "main");
```

---

## 5. Python Plugin Bridge (`ChronoDAGPlugin`)

Located at [`sdk/python/`](../sdk/python/) (`dependencies = []`):

```python
from chronodag import ChronoDAGPlugin

plugin = ChronoDAGPlugin()

# Inspect or deploy host configurations programmatically
plugin.install("codex", dry_run=True, print_only=True)
cfg = plugin.mcp_config("antigravity")
env = plugin.env_for("deepseek", proxy_url="http://127.0.0.1:8787")

# Invoke any of the 8 native MCP tools directly over stdio JSON-RPC 2.0
tools = plugin.mcp_list_tools()
bisect = plugin.mcp_call("chronodag_bisect", {"capsule_path": "core/examples/fixtures/auth-jwt-regression.atrace"})
```
