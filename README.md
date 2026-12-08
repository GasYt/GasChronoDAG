<div align="center">

<img src="./docs/assets/hero-banner.svg" alt="ChronoDAG Hero Banner" width="100%" />

<br/>

[![CI](https://img.shields.io/github/actions/workflow/status/gaoyitao403-hub/GasChronoDAG/ci.yml?branch=main&label=CI&style=flat-square&logo=githubactions&logoColor=white)](https://github.com/gaoyitao403-hub/GasChronoDAG/actions/workflows/ci.yml)
[![Live Studio](https://img.shields.io/badge/Live_Studio-Zero--Backend_WASM-22D3EE?style=flat-square&logo=webassembly&logoColor=white)](https://gaoyitao403-hub.github.io/GasChronoDAG/)
[![Go Engine](https://img.shields.io/badge/Go-1.26_Pure_Stdlib-00ADD8?style=flat-square&logo=go&logoColor=white)](./core/go.mod)
[![JS/TS SDK](https://img.shields.io/badge/JS%2FTS_SDK-%40chronodag%2Fsdk-F59E0B?style=flat-square&logo=typescript&logoColor=white)](./sdk/js/package.json)
[![Python SDK](https://img.shields.io/badge/Python_SDK-Zero_Dependencies-34D399?style=flat-square&logo=python&logoColor=white)](./sdk/python/pyproject.toml)
[![MCP](https://img.shields.io/badge/MCP_Server-8_Native_Tools-A855F7?style=flat-square)](./docs/INTEGRATIONS.md)
[![License](https://img.shields.io/badge/License-Apache_2.0-64748B?style=flat-square)](./LICENSE)

**English** | [简体中文](./README.zh-CN.md)

### **Git + Perfetto + Godbolt Compiler Explorer for Autonomous AI & MCP Agents.**

*Record deterministic `.atrace` time-capsules (LLM + MCP + Merkle CoW workspace), replay & fork parallel agent universes at **0 token cost**, diagnose byte-exact KV-Cache prefix avalanches across `anthropic`/`openai`/`gemini`/`deepseek`/`vllm`, compile prompts with `ContextCC (-O0..-O3)`, isolate root-cause poison blocks via $O(\log_2 N)$ Causal Bisect + `ddmin`, and plug into **Antigravity, Claude Code, Codex, DeepSeek, Cursor, Windsurf, Cline, Hermes, JS/TS, and Python** with one command.*

</div>

---

## Why ChronoDAG?

Modern multi-step coding and MCP agents fail in ways that traditional JSONL trace viewers cannot debug:

1. **Irreproducible Side Effects**: Re-running a 32-step agent to inspect a step-29 test failure burns fresh API tokens, diverges stochastically, and mutates your disk without clean rollback points.
2. **Silent KV-Cache Avalanches**: A single ISO timestamp injected into `SystemPrompt` or two shuffled MCP tool schemas invalidates tens of thousands of prefix KV blocks—inflating dollar spend by $3\times$–$10\times$ and degrading TTFT without throwing a single error.
3. **Naive Truncation Traps**: Sliding-window prompt truncation pops old messages from the front, shifting every downstream token index and **destroying prefix cache hits on every turn**.
4. **Linear $O(N)$ Forensic Slogging**: Engineers waste hours scanning 40k-token histories trying to separate the true root-cause step from downstream cascade noise.

**ChronoDAG** replaces ad-hoc logging with a **single zero-CGO Pure-Go engine** compiled both to a **native single-binary CLI** and an **offline client-side WebAssembly module (`chronodag.wasm`)**.

---

## Architecture Overview

```mermaid
flowchart LR
    subgraph Runtime["Agent & MCP Runtime"]
        Agent["Unmodified Python / TS / Go Agent"]
        WS["Local Workspace Disk"]
    end

    subgraph Intercept["Dual-Protocol Transparent Proxy"]
        HTTP["HTTP/1.1 + SSE Proxy (OpenAI / Anthropic / Gemini)"]
        MCP["MCP JSON-RPC 2.0 Interceptor"]
    end

    subgraph Core["Pure-Go ChronoDAG Engine (CLI + GOOS=js GOARCH=wasm)"]
        Merkle["SHA-256 CAS + Merkle CoW FS"]
        DAG["Multiverse Execution DAG & Fork"]
        Radix["4-Backend Radix KV-Cache Simulator"]
        CCC["ContextCC IR Compiler (-O0..-O3)"]
        Bisect["2-Phase Causal Bisect + ddmin"]
    end

    Atrace[(".atrace Capsule (CDAG\\x01)")]
    Studio["ChronoDAG Studio (Static React 19 + WASM)"]

    Agent -->|"OPENAI_BASE_URL / ANTHROPIC_BASE_URL"| HTTP
    Agent -->|"JSON-RPC 2.0"| MCP
    WS <-->|"Snapshot / Materialize"| Merkle
    HTTP --> DAG
    MCP --> DAG
    Merkle --> Atrace
    DAG --> Atrace
    Atrace --> Radix
    Radix <--> CCC
    Atrace --> Bisect
    Atrace ==>|"100% Local Browser Drag & Drop"| Studio
```

---

## Deploy Anywhere: Universal Plugin & SDK Matrix

ChronoDAG v0.2.0 exposes a **native 8-tool MCP stdio server (`chronodag mcp-serve`)**, an **idempotent cross-host auto-installer (`chronodag install <host>`)**, turnkey bundles under [`plugins/`](./plugins/), and zero-dependency **JS/TS (`@chronodag/sdk`)** & **Python (`chronodag`)** SDKs.

```bash
# One-command deployment across your agent hosts (automatic .bak backups & clean uninstall)
chronodag install antigravity     # Full Antigravity bundle (chronodag_mcp + Skill + Rules + Logo)
chronodag install claude-code     # Claude Code MCP + `chronodag wrap -host claude`
chronodag install codex           # OpenAI Codex CLI (~/.codex/config.toml [mcp_servers.chronodag])
chronodag install cursor          # Cursor / Windsurf / Cline / Claude Desktop JSON merge
chronodag install deepseek        # DeepSeek 64-tok 90%-discount Context Caching proxy + env
chronodag install all --dry-run   # Preview all 10 supported hosts without writing disk
```

| Ecosystem / Host | Install / Entry Point | Native Integration |
| :--- | :--- | :--- |
| **Google Antigravity** | `chronodag install antigravity` | Full plugin bundle (`plugins/antigravity/`, `chronodag_mcp` 8 tools + Skill + Rules) |
| **Claude Code & Desktop** | `chronodag install claude-code` / `claude-desktop` | Idempotent MCP JSON merge + `chronodag wrap -host claude` |
| **OpenAI Codex CLI** | `chronodag install codex` | Comment-preserving TOML `[mcp_servers.chronodag]` + `chronodag wrap -host codex` |
| **DeepSeek (`chat`/`reasoner`)** | `chronodag wrap -host deepseek -- <cmd>` | `DEEPSEEK_BASE_URL` proxy + 64-tok 90% discount KV policy (`3.2% -> 86.7%` hit, `-77.2%` cost on `-O1`) |
| **Cursor / Windsurf / Cline / Hermes** | `chronodag install cursor\|windsurf\|cline\|hermes` | Turnkey MCP JSON/TOML + proxy templates (`plugins/universal-mcp/`) |
| **Universal JS/TS SDK** | [`sdk/js/`](./sdk/js/) (`@chronodag/sdk`, 0 deps) | `ChronoDAGClient`, `createFetchInterceptor()`, `ChronoDAGProxySession`, `ChronoDAGMCPClient`, `ChronoDAGWasm` |
| **Python SDK** | [`sdk/python/`](./sdk/python/) (`chronodag`, 0 deps) | `ChronoSession`, `@trace`, `DeepSeekAdapter`, `ChronoDAGPlugin` (`install` / `mcp_call`) |
| **Live Browser Studio** | [`gaoyitao403-hub.github.io/GasChronoDAG`](https://gaoyitao403-hub.github.io/GasChronoDAG/) | 100% offline `chronodag.wasm` + interactive `Plug & Deploy` modal |

See [`docs/INTEGRATIONS.md`](./docs/INTEGRATIONS.md) for full host config paths, all 8 MCP tool schemas, and JS/TS/Python recipes.

---

## Live Zero-Backend WebAssembly Studio

ChronoDAG Studio (`web/`) runs the exact same Go engine compiled to `chronodag.wasm` directly in your browser—**zero backend server, zero API keys required, and private `.atrace` capsules never leave local memory**.

Preloaded with **3 realistic multi-step engineering incident capsules**:
- `auth-jwt-regression.atrace` — 32-step JWT authentication fix regression with 2 counterfactual branches & stale-config poisoning at step 19.
- `kv-cache-avalanche.atrace` — 28-step multi-MCP agent suffering dynamic timestamp + tool-schema reordering prefix busts.
- `infinite-test-loop.atrace` — 24-step test-fixing death loop packed with overwritten `read_file` blocks and redundant error stacks.

**4 Aerospace-Grade Diagnostic Views:**
1. **Multiverse DAG Graph**: Interactive counterfactual timeline graph, one-click branching (`prompt_edit`, `tool_override`, `context_compile`), and side-by-side universe diffing.
2. **Time-Travel Inspector**: Synchronized step scrubber displaying LLM prompts/responses, MCP JSON-RPC payloads, Merkle file trees, and line-level Unified Code Diffs.
3. **KV-Cache X-Ray & Godbolt `ContextCC` View**: Block-aligned Radix Waterfall (`anthropic` / `openai` / `gemini` / `vllm`), byte-exact bust microscope, and live `-O0 -> -O1 -> -O2 -> -O3` Context IR compiler diffs.
4. **Causal Bisect Lab**: $O(\log_2 N)$ temporal binary search trace, Zeller `ddmin` minimal poison context blocks, and Causal Responsibility Score (CRS) rankings.

---

## 30-Second Quickstart

### 1. Build CLI, WASM Engine & Demo Capsules

```powershell
# Windows (PowerShell 5.1+)
powershell -ExecutionPolicy Bypass -File .\scripts\build.ps1
```

```bash
# Linux / macOS
(cd core && go build -o ../bin/chronodag ./cmd/chronodag)
./bin/chronodag demo
```

### 2. CLI Workflow: X-Ray, Compile (`-O2`/`-O3`), Causal Bisect & Fork

```bash
# Audit KV-Cache prefix busts across Anthropic / OpenAI / Gemini / vLLM
./bin/chronodag xray -backend anthropic core/examples/fixtures/kv-cache-avalanche.atrace

# Compile context with ContextCC (-O1 prefix hoist, -O2 dead-read/loop fold, -O3 epoch paging)
./bin/chronodag compile -O3 -backend anthropic core/examples/fixtures/infinite-test-loop.atrace

# Isolate root-cause step & minimal poison context block in O(log2 N) probes
./bin/chronodag bisect core/examples/fixtures/auth-jwt-regression.atrace

# Launch zero-token deterministic replay server
./bin/chronodag replay -listen 127.0.0.1:18080 core/examples/fixtures/auth-jwt-regression.atrace
```

### 3. Zero-Dependency Python SDK (`sdk/python/`)

```python
from chronodag import ChronoSession, trace, openai_client_kwargs

@trace(name="inspect_jwt_config", kind="tool_call")
def inspect_config(path: str) -> dict:
    return {"path": path, "clock_skew_sec": 30}

# 1. Transparently record LLM HTTP/SSE calls into a self-verifying .atrace capsule
with ChronoSession("incident.atrace", mode="record", upstream_url="https://api.openai.com") as sess:
    # Automatically injects OPENAI_BASE_URL / ANTHROPIC_BASE_URL -> local ChronoDAG proxy
    resp = sess.client().openai_chat(
        model="gpt-4o",
        messages=[{"role": "user", "content": "Diagnose JWT clock skew regression."}],
    )
    inspect_config("config/jwt.yaml")

# 2. Replay deterministically at ZERO token cost (works completely air-gapped)
with ChronoSession("incident.atrace", mode="replay") as replay_sess:
    same_resp = replay_sess.client().openai_chat(
        model="gpt-4o",
        messages=[{"role": "user", "content": "Diagnose JWT clock skew regression."}],
    )

# 3. Run KV-Cache X-Ray & ContextCC -O2 directly from Python
print(replay_sess.xray(backend="anthropic"))
print(replay_sess.compile(opt_level="O2", backend="anthropic"))
```

---

## Empirical Benchmarks

> **100% Real Measured Numbers** — Every value below is generated directly by [`benchmarks/run_benchmarks.py`](./benchmarks/run_benchmarks.py) against the compiled native `chronodag` binary. Full raw JSON telemetry, hardware profile, and 48-cell matrices live in [`benchmarks/RESULTS.md`](./benchmarks/RESULTS.md).

<!-- BENCHMARK_SUMMARY_START -->
#### (a) Merkle CoW Workspace Storage & (b) Transparent Proxy Overhead

| Benchmark Dimension | Workload / Transport | Measured Result |
| :--- | :--- | :--- |
| **Merkle CoW Incremental Compression** | 100 steps × 500 Go files (`51.96 MB` naive copy) | **`666.73 KB` `.atrace` (`79.81x` compression · `98.75%` saved)** |
| **Merkle CoW Snapshot & Diff Latency** | 500-file disk scan / Step 1 -> 100 diff (297 files) | **Snapshot P50 `113.20 ms`** (P99 `159.15 ms`) · **Diff P50 `45.37 ms`** |
| **HTTP JSON `RECORD` Proxy Overhead** | 120 reqs vs direct localhost (`0.951 ms` P50) | **P50 `1.655 ms` (`+0.704 ms` overhead)** · **P99 `+1.691 ms`** |
| **Streaming SSE `RECORD` Proxy Overhead** | 120 SSE streams vs direct (`0.967 ms` P50) | **P50 `1.688 ms` (`+0.721 ms` overhead)** · **P99 `+1.068 ms`** |
| **Zero-Token `REPLAY` Proxy Latency** | 120 offline deterministic replay requests | **P50 `1.306 ms`** · **P99 `15.854 ms`** · **`0` upstream calls / `$0.00`** |

#### (c) `ContextCC` Optimization Matrix Highlights (48 Real Runs Across 4 Backends)

| Incident Capsule | Backend Policy | Opt Comparison | KV Hit Rate | Token Reduction | USD Cost Savings | TTFT Speedup |
| :--- | :---: | :---: | ---: | ---: | ---: | ---: |
| `kv-cache-avalanche.atrace` | `anthropic` | `-O0 -> -O1` | `0.0% -> 85.3%` | `0.0%` *(lossless)* | **`-78.7%`** | **`2.50x`** |
| `kv-cache-avalanche.atrace` | `vllm` | `-O0 -> -O1` | `4.0% -> 87.7%` | `0.0%` *(lossless)* | **`-77.9%`** | **`3.78x`** |
| `kv-cache-avalanche.atrace` | `gemini` | `-O0 -> -O1` | `0.0% -> 83.2%` | `0.0%` *(lossless)* | **`-62.0%`** | **`2.16x`** |
| `kv-cache-avalanche.atrace` | `openai` | `-O0 -> -O3` | `0.0% -> 79.5%` | `-7.2%` | **`-44.1%`** | **`2.22x`** |
| `infinite-test-loop.atrace` | `vllm` | `-O0 -> -O2` | `75.4% -> 71.3%` | **`-50.8%`** | **`-45.2%`** | **`1.67x`** |
| `infinite-test-loop.atrace` | `openai` | `-O0 -> -O3` | `86.0% -> 68.3%` | **`-51.8%`** | **`-44.3%`** | **`1.09x`** |
| `auth-jwt-regression.atrace` | `anthropic` | `-O0 -> -O1` | `73.2% -> 81.4%` | `0.0%` *(lossless)* | **`-23.1%`** | **`1.17x`** |
| `auth-jwt-regression.atrace` | `openai` | `-O0 -> -O3` | `73.2% -> 66.8%` | **`-28.6%`** | **`-25.0%`** | **`1.10x`** |

#### (d) Two-Phase Causal Bisect Convergence & Localization Accuracy

| Trace Capsule | Timeline Steps ($N$) | Binary Probes | Speedup vs Linear | Localized Step | Top-1 Exact | `ddmin` Poisons | Top-1 / Top-2 CRS |
| :--- | ---: | ---: | ---: | :---: | :---: | ---: | :---: |
| `auth-jwt-regression.atrace` | `32` | **`5`** | **`6.40x`** | `step 19` | **PASS** | `1` | `1.000 / 0.480` |
| `kv-cache-avalanche.atrace` | `28` | **`4`** | **`7.00x`** | `step 1` | **PASS** | `1` | `1.000 / 0.391` |
| `infinite-test-loop.atrace` | `24` | **`4`** | **`6.00x`** | `step 7` | **PASS** | `1` | `1.000 / 0.408` |
| `synthetic-scale-N64.atrace` | `64` | **`6`** | **`10.67x`** | `step 41` | **PASS** | `1` | `1.000 / 0.391` |
| `synthetic-scale-N128.atrace` | `128` | **`7`** | **`18.29x`** | `step 83` | **PASS** | `1` | `1.000 / 0.391` |

*Ground-Truth Top-1 Accuracy: **100.0%** (4/4) · Average Speedup vs. Linear Scan: **8.73x** · CLI Latency: `20.3–26.5 ms`.*
<!-- BENCHMARK_SUMMARY_END -->

---

## How ChronoDAG Compares

| Capability | **ChronoDAG** | LangSmith / Arize Phoenix | Promptfoo / Eval Suites | Raw Git + Logs | vLLM / SGLang APC |
| :--- | :---: | :---: | :---: | :---: | :---: |
| **Merkle CoW Workspace Versioning per Step** | **Native (Zero `.git` Pollution)** | No | No | Pollutes User Git | No |
| **Zero-Token Offline Deterministic Replay** | **Yes (HTTP/SSE + MCP)** | Trace Viewer Only | Re-runs Live API | No | No |
| **Counterfactual Multiverse Branching & Diff** | **Native DAG + Code Diff** | No | Static Matrix | Manual | No |
| **Byte-Exact Multi-Backend KV-Cache X-Ray** | **4 Policies + Ghost LRU** | Basic Token Counts | No | No | Runtime Only (No Audit) |
| **IR Context Compiler (`-O0`..`-O3`)** | **Def-Use + Epoch Paging** | No | No | No | No |
| **$O(\log_2 N)$ Causal Bisect + `ddmin`** | **Built-in + CRS Ranking** | No | No | `git bisect` (No Context) | No |
| **Zero-Backend Browser WASM IDE** | **100% Client-Side WASM** | Cloud / Docker DB | Local Node Server | CLI Only | GPU Cluster |

---

## Documentation & Deep Dives

- **Universal Plugin & Integration Guide**: [`docs/INTEGRATIONS.md`](./docs/INTEGRATIONS.md) — One-command installer (`antigravity`, `claude-code`, `codex`, `deepseek`, `cursor`, `windsurf`, `cline`, `hermes`), 8 native MCP tools, `@chronodag/sdk` (JS/TS), and `DeepSeekAdapter` / `ChronoDAGPlugin`.
- **RFC Container Specification**: [`docs/SPEC_ATRACE.md`](./docs/SPEC_ATRACE.md) — Normative `.atrace` v1 (`CDAG\x01`) wire framing, two-tier SHA-256 verification, and deterministic Merkle rules.
- **Systems Architecture Whitepaper**: [`docs/ARCHITECTURE.md`](./docs/ARCHITECTURE.md) — Formal data structures, $O(|\Delta|\cdot D)$ subtree-pruning proofs, Leaf-First Radix LRU, `ContextCC` IR passes, and Zeller `ddmin`.
- **Reproducible Benchmark Report**: [`benchmarks/RESULTS.md`](./benchmarks/RESULTS.md) — Empirical measurements across Merkle CoW, Proxy Overhead, 4-Backend ContextCC Matrix, and Causal Bisect.
- **Source Walkthrough & AI Infra Engineering Guide (中文)**: [`docs/INTERVIEW_AND_APPLICATION_GUIDE.md`](./docs/INTERVIEW_AND_APPLICATION_GUIDE.md).
- **Contributing Guide**: [`CONTRIBUTING.md`](./CONTRIBUTING.md) · **License**: [Apache-2.0](./LICENSE).
