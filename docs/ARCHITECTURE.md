# ChronoDAG Systems Architecture Whitepaper

> **Deterministic Time-Travel Debugging, Counterfactual Multiverse Execution, Multi-Backend Radix KV-Cache Simulation, and Optimizing Context Compilation (`ContextCC`) for Autonomous AI Agents.**

---

## 1. Executive Summary & Problem Statement

Production autonomous coding and MCP agents operate as long-horizon, stateful feedback loops coupled simultaneously to **non-deterministic remote LLM APIs**, **external Model Context Protocol (MCP) tool servers**, and **mutating local filesystem workspaces**. Traditional observability stacks (append-only JSONL traces or OpenTelemetry span viewers) suffer from four structural blind spots:

1. **No Filesystem Causality**: Span logs record that `edit_file("auth/jwt.go")` ran at step 19, but fail to version the exact workspace state before and after every tool mutation—making instant state rollback impossible without polluting user Git history.
2. **Prohibitive Cost & Drift of Live Re-Execution**: Re-running a 32-step agent workflow to reproduce a step-29 failure burns tens of thousands of tokens and frequently diverges at step 3 due to sampling variance or live environment changes.
3. **Invisible KV-Cache Avalanches**: Injecting a dynamic timestamp into a system prompt, reordering MCP tool schemas, or mutating mid-history messages silently invalidates tens of thousands of prefix KV-Cache blocks—inflating dollar cost by $3\times$–$10\times$ and degrading Time-To-First-Token (TTFT) without surfacing any HTTP error.
4. **Linear $O(N)$ Root-Cause Hunting**: When an agent fails its test suite at step 32, engineers manually inspect dozens of 40k-token prompts to distinguish the true root-cause mutation from downstream cascade noise.

**ChronoDAG** solves all four problems inside a **single pure-Go engine** compiled simultaneously to a **native single-binary CLI (`chronodag`)** and an **in-browser zero-backend WebAssembly module (`chronodag.wasm`)**:

```mermaid
flowchart TB
    subgraph Agent["Autonomous Agent & MCP Runtime (Unmodified Code)"]
        SDK["Python / TS / Go Agent + @trace"]
        FS["Workspace Filesystem"]
    end

    subgraph Gateway["ChronoDAG Dual-Protocol Interception Layer"]
        Proxy["HTTP/1.1 & SSE LLM Proxy (OpenAI / Anthropic / Gemini)"]
        MCPTap["MCP JSON-RPC 2.0 Stdio/HTTP Interceptor"]
    end

    subgraph Engine["ChronoDAG Pure-Go Core (Native CLI + Browser WASM)"]
        CAS["SHA-256 Gzip CAS Store"]
        Merkle["Hierarchical Merkle CoW FS & O(delta) DiffTrees"]
        DAG["Multiverse Execution DAG & Counterfactual Fork Engine"]
        Radix["4-Backend Block-Aligned Radix KV-Cache Simulator"]
        CCC["ContextCC Optimizing Compiler (Context IR: -O0..-O3)"]
        Bisect["2-Phase Causal Bisect (O(log N) Temporal + ddmin + CRS)"]
    end

    Atrace[(".atrace Self-Verifying Capsule (CDAG\\x01)")]
    Studio["ChronoDAG Studio (Static React 19 + WASM on GitHub Pages)"]

    SDK -->|"OPENAI_BASE_URL / ANTHROPIC_BASE_URL"| Proxy
    SDK -->|"JSON-RPC 2.0"| MCPTap
    FS <-->|"SnapshotDir / Materialize"| Merkle
    Proxy --> DAG
    MCPTap --> DAG
    Merkle --> CAS
    DAG --> CAS
    CAS <--> Atrace
    Atrace --> Radix
    Radix <--> CCC
    Atrace --> Bisect
    Atrace ==>|"Zero-Backend Drag & Drop"| Studio
```

---

## 2. Sub-System I: Content-Addressable Storage & Hierarchical Merkle CoW Filesystem

### 2.1 Dual-Mode SHA-256 CAS (`core/internal/cas`)

All workspace blobs and directory tree descriptors reside in a content-addressed store keyed by their lowercase 64-hex-character SHA-256 digest $h = \text{SHA256}(B)$:

- **`MemoryStore`**: Thread-safe (`sync.RWMutex`) in-memory store with optional transparent `gzip` compression, powering browser WASM execution and `.atrace` decoding.
- **`DiskStore`**: Two-level prefix-sharded object directory (`<root>/objects/<h[0:2]>/<h[2:64]>`) modeled after Git's loose object store. Each on-disk object prefixes a 1-byte explicit codec tag (`0x00` = raw, `0x01` = `gzip`) to eliminate magic-byte ambiguity when storing user `.gz` files, commits writes atomically via sibling temp-file `os.Rename`, and re-verifies $\text{SHA256}(\text{decompress}(P)) = h$ on every `Get(h)` read.

### 2.2 Hierarchical Merkle Tree & $O(|\Delta| \cdot D)$ Subtree-Pruning Diff (`core/internal/merkle`)

A workspace directory $T$ is recursively hashed bottom-up into domain-separated `TreeNode` JSON objects (`format = "chronodag.merkle.tree.v1"`) whose `Entries` are sorted lexicographically by POSIX-normalized segment name:

$$H(T) = \text{SHA256}\Big(\text{CanonicalJSON}\big(\{(e_i.\text{name},\ e_i.\text{kind},\ e_i.\text{hash},\ e_i.\text{mode},\ e_i.\text{size})\}_{i=1}^{k}\big)\Big)$$

#### Theorem 1 (Subtree-Pruning Diff Complexity)
Let $T_a$ and $T_b$ be two workspace trees of $F$ total files, maximum directory depth $D$, and maximum branching factor $B$, differing in $|\Delta|$ modified files. Because SHA-256 is collision-resistant, any unmodified directory subtree $S$ satisfies $H(S_a) = H(S_b)$ and is pruned in $O(1)$ hash comparison by `diffSubtrees`. Only ancestor directories along paths to the $|\Delta|$ modified files are expanded via a linear two-pointer sorted merge over `Entries`.

- **Tree Traversal Time Complexity**: $O(|\Delta| \cdot D \cdot B)$ (versus $O(F)$ full workspace scan), plus $O(\sum_{f \in \Delta} L_f \cdot d_f)$ Myers/LCS line-level Unified Diff construction only on changed text files.
- **Incremental Space Complexity across $N$ Agent Steps**: If an agent modifies $c \ll F$ files per step, total unique CAS blobs stored across $N$ steps is $O(F + N \cdot c \cdot D)$ rather than $O(N \cdot F)$. Steps without filesystem mutations inherit `parent.FSTreeHash` in $O(1)$ zero-allocation Copy-on-Write reference.

---

## 3. Sub-System II: Multiverse Execution DAG & Dual-Protocol Replay/Fork Gateway

### 3.1 Formal Execution Multiverse Model (`core/internal/dag`)

A capsule defines a rooted tree (directed acyclic graph) $\mathcal{G} = (V, E, \mathcal{B})$ where each vertex $v \in V$ is an immutable `ExecutionNode` with unique parent pointer $\pi(v) \in V \cup \{\varnothing\}$, causal step index $s(v) = s(\pi(v)) + 1$, workspace Merkle root $H_{\text{FS}}(v)$, and typed payload (`LLMSnapshot`, `MCPPayload`, or `AssertionResult`).

Each branch $b \in \mathcal{B}$ tracks `(headNodeID, parentBranch, forkedFromNodeID, mutation)`. Reconstructing any branch's complete causal timeline $\text{Timeline}(b)$ walks parent pointers from $b.\text{headNodeID}$ to the root with cycle-detection set $S$ in $O(|T_b|)$ time and shares all prefix nodes prior to `forkedFromNodeID` with zero duplication. Computing `LCA(u, v)` and `ComputeBranchDiff(b_1, b_2)` executes in $O(|T_{b_1}| + |T_{b_2}|)$ plus one Merkle `DiffTrees(headA, headB)` pass.

### 3.2 Record / Zero-Token Replay / Counterfactual Fork State Machine (`core/internal/proxy` & `core/internal/mcp`)

ChronoDAG intercepts agent traffic transparently at the wire boundary via environment injection (`OPENAI_BASE_URL`, `ANTHROPIC_BASE_URL`, `GEMINI_API_BASE`) and JSON-RPC 2.0 MCP wrapping:

| Mode | Upstream Network Traffic | Token Spend | Operational Semantics |
| :--- | :--- | :--- | :--- |
| **`RECORD`** | Live pass-through (HTTP + streaming SSE tap) | $100\%$ normal | Parses OpenAI, Anthropic, and Gemini wire payloads on-the-fly, snapshots workspace Merkle state, strips auth headers, and appends `ExecutionNode`s. |
| **`REPLAY`** | **Zero** (100% air-gapped capable) | **$0$ Tokens ($0.00)** | Matches incoming requests deterministically against recorded branch timeline steps and replays exact HTTP JSON or chunked SSE streams locally in sub-millisecond latency. |
| **`FORK`** | Zero up to `forkNode`; live or counterfactual thereafter | Prefix = $0$ Tokens | Replays steps $1 \dots k$ deterministically at zero cost, materializes workspace `FSTreeHash(v_k)`, injects `MutationSpec` (`prompt_edit`, `tool_override`, `model_switch`, `context_compile`), and records a new divergent universe branch $b'$. |

---

## 4. Sub-System III: Multi-Backend Block-Aligned Radix KV-Cache Simulator

Modern LLM inference engines cache prefill Key/Value tensors strictly along **contiguous, block-aligned token prefixes**. A single mutated byte near the start of a prompt changes the block hash of that physical page and **every subsequent block** due to causal self-attention conditioning.

### 4.1 Four Physical Backend Policies (`core/internal/kvcache/policy.go`)

ChronoDAG models four distinct industrial KV-Cache architectures:

| Backend Policy | Physical Block Size ($B$) | Min Cacheable Prefix ($M_{\min}$) | Pool Capacity ($C_{\max}$ Blocks) | Input / Cache Write / Cache Read ($\$ / 1\text{M}$ tok) | Prefill Throughput |
| :--- | :---: | :---: | :---: | :---: | :---: |
| **`anthropic`** | $128$ tok | $1,024$ tok | $2,048$ ($262\text{K}$ tok) | $\$3.00\ /\ \$3.75\ (+25\%)\ /\ \$0.30\ (-90\%)$ | $16.0\ \text{tok/ms}$ |
| **`openai`** | $128$ tok | $1,024$ tok | $4,096$ ($524\text{K}$ tok) | $\$2.50\ /\ \$2.50\ (+0\%)\ /\ \$1.25\ (-50\%)$ | $22.0\ \text{tok/ms}$ |
| **`gemini`** | $256$ tok | $1,024$ tok | $4,096$ ($1.04\text{M}$ tok) | $\$1.25\ /\ \$1.25\ (+0\%)\ /\ \$0.3125\ (-75\%)$ | $28.0\ \text{tok/ms}$ |
| **`vllm`** (PagedAttention APC) | $16$ tok | $16$ tok | $384$ ($6,144$ tok local GPU HBM) | $\$0.80\ /\ \$0.80\ /\ \$0.08$ | $11.0\ \text{tok/ms}$ |

### 4.2 Leaf-First LRU Radix Prefix Tree & Ghost Eviction Forensics (`core/internal/kvcache/radix.go`)

Inspired by SGLang's **RadixAttention** and vLLM's **Automatic Prefix Caching (APC)**, ChronoDAG partitions tokenized prompts $X = (x_0, \dots, x_{L-1})$ into $\lfloor L / B \rfloor$ full blocks $K_j = X[jB : (j+1)B]$ hashed via 64-bit FNV-1a chain hashing and inserts them into a block-level `RadixTree`:

1. **Leaf-First LRU Eviction**: When `residentCount > MaxCachedBlocks`, `evictIfNeeded` selects the resident **leaf** block (`residentChildren == 0`) with minimum logical access clock `lastAccessTick` (breaking ties by deepest `depth`). Evicting leaves first guarantees that every resident block's causal ancestor prefix remains resident and contiguous.
2. **Ghost Node Retention for Eviction Forensics**: Evicted nodes remain in the Radix topology with `resident = false` and `evictedStep = s`. When a future step matches active blocks followed by evicted ghost blocks, `diagnoseStepBust` definitively distinguishes **HBM capacity thrashing (`CACHE_EVICTION`)** from **prompt prefix mutation**!
3. **Byte-Exact Bust Microscope (`analyzer.go`)**: Every token retains its exact UTF-8 byte span `[ByteStart, ByteEnd)` and logical prompt section (`system`, `tools`, `messages[i]`). Computing the Longest Common Token Prefix $\ell = \text{LCP}(X_{t-1}, X_t)$ pinpoints the exact diverging byte offset in $O(\min(|X_{t-1}|, |X_t|))$ time and classifies root causes into five actionable categories:
   - `DYNAMIC_TIMESTAMP` (volatile ISO-8601 clocks, Unix epochs, UUIDs, or request nonces in static sections);
   - `TOOL_SCHEMA_REORDER` (non-deterministic map/MCP tool registration permutations with identical tool sets);
   - `MID_HISTORY_EDIT` (in-place pruning or editing of previously committed conversation turns);
   - `CACHE_EVICTION` (working set overflow evicting previously cached prefix blocks in finite pools such as `vllm`);
   - `BELOW_MIN_THRESHOLD` (clean prefix shorter than $M_{\min} = 1,024$ tokens).

---

## 5. Sub-System IV: `ContextCC` Optimizing Context Compiler (`core/internal/compiler`)

`ContextCC` treats an LLM prompt history not as opaque strings, but as an executable program lifted into a typed **Context Intermediate Representation (`Context IR`)** with explicit **Def-Use dataflow edges** (`irNodes`, `irEdges`):

- **IR Node Kinds**: `StaticSystem`, `ToolSchema`, `UserTurn`, `Reasoning`, `FileRead(path)`, `FileWrite(path)`, `ErrorTrace(signature)`.
- **Dataflow Edges**:
  - *Overwrite / Kill Edge*: A newer `FileRead(p)` or `FileWrite(p)` at step $t_2$ kills any prior `FileRead(p)` at step $t_1 < t_2$ because the earlier read reflects stale or redundant workspace contents.
  - *Retry-Cycle Edge*: Consecutive failed tool/test `ErrorTrace` turns superseded by a subsequent successful turn form a collapsible error-retry subgraph.

### Four Progressive Optimization Levels (`-O0` to `-O3`)

| Level | Active Compiler Passes | Transformation & Prefix-Stability Invariant |
| :--- | :--- | :--- |
| **`-O0`** | *Baseline (Identity)* | Emits raw recorded prompt window; exposes baseline KV hit rate, token bloat, and bust events. |
| **`-O1`** | `CanonicalPrefixHoist` | **100% Semantically Lossless**: Canonically sorts `ToolDef` schemas and JSON parameter keys lexicographically; extracts volatile timestamps/UUIDs out of `SystemPrompt` and hoists invariant system + tool definitions to prefix offset `0`, moving dynamic session metadata to a tail epilogue. Eliminates `DYNAMIC_TIMESTAMP` and `TOOL_SCHEMA_REORDER` busts completely. |
| **`-O2`** | `-O1` + `DeadReadElimination` + `FailedLoopFolding` | **Liveness-Guided Dead Context Elimination**: Replaces killed historical `FileRead(p)` payloads with compact `[ContextCC Tombstone: superseded by step k]` pointers, and folds $m$-turn failed retry loops into concise diagnostic summaries while preserving causal outcomes. |
| **`-O3`** | `-O2` + `VirtualPageSwap` | **OS-Style Virtual Context Paging**: Evicts cold, high-token historical blocks beyond the active working window into a content-addressed `PageDirectory` (`pageID -> sha256, resourceKey, summary`), bounding peak prompt working set to prevent `vllm` HBM `CACHE_EVICTION` and maximize TTFT speedup. |

---

## 6. Sub-System V: Two-Phase Causal Bisect Engine (`core/internal/bisect`)

Given a failed branch timeline $T = (v_1, v_2, \dots, v_N)$ where $P(v_1) = \text{PASS}$ and $P(v_N) = \text{FAIL}$, ChronoDAG isolates **when** and **why** the agent broke in two sub-linear phases:

### Phase 1: Temporal Binary Search — $O(\log_2 N)$
Evaluates monotonic failure predicate $P(v_{\text{mid}})$ (either offline against capsule invariant signals in WASM/unit tests, or via `Materialize(H_{\text{FS}}(v_{\text{mid}}))` + shell test command `chronodag bisect -cmd "..."` in CLI):

$$\text{Probes}_{\text{temporal}}(N) = \lceil \log_2 N \rceil$$

For a 32-step incident trace, Phase 1 isolates the exact first-failing transition node $v_{c^*}$ (e.g., step 19) in **5 probes** instead of 32 sequential replays.

### Phase 2: Zeller's `ddmin` Context Delta Debugging & Causal Responsibility Score (CRS)
Once culprit node $v_{c^*}$ is located, its input context consists of $m$ discrete `ContextBlock`s $\mathcal{C} = \{b_1, \dots, b_m\}$ (system clauses, tool outputs, stale config reads, error traces). Applying Andreas Zeller's **`ddmin`** algorithm partitions $\mathcal{C}$ into $n=2$ subsets (doubling granularity up to $m$ only when subsets pass) to isolate a **1-minimal poison context subset** $\mathcal{C}^* \subseteq \mathcal{C}$ in $O(|\mathcal{C}^*| \log_2 m)$ tests (worst-case $m^2$, typically $\le 2 \log_2 m$ when $|\mathcal{C}^*| = 1$).

Finally, every timeline node $v_i$ receives a normalized **Causal Responsibility Score** $\text{CRS}(v_i) \in [0, 1]$:

$$\text{CRS}(v_i) = \text{clip}_{[0,1]}\Big(w_{\text{temp}} \cdot \mathbb{I}[i = c^*] + w_{\text{prox}} \cdot e^{-\lambda |c^* - i|} \cdot \mathbb{I}[i \le c^*] + w_{\text{ddmin}} \cdot I_{\text{poison}}(v_i) + w_{\text{mut}} \cdot \Delta_{\text{state}}(v_i)\Big)$$

ranking the true root-cause step at Top-1 while quantifying contributing upstream poison blocks (such as a stale configuration read two steps earlier).

---

## 7. Sub-System VI: Zero-CGO Pure-Go to WebAssembly Studio Architecture

Because `core/` is engineered in **100% pure Go standard library with zero CGO and zero `os/exec` coupling in engine packages**, the exact same Go source files compile directly to `web/public/wasm/chronodag.wasm` (`GOOS=js GOARCH=wasm`).

`core/cmd/wasm` exposes seven synchronous, panic-guarded (`defer recover()`) JSON RPC entrypoints on `window.ChronoDAG`:
1. `loadCapsule(base64Atrace)`
2. `getDAG(capsuleId)`
3. `diffFS(capsuleId, nodeA, nodeB)`
4. `analyzeKVCache(capsuleId, branch, backend)`
5. `compileContext(capsuleId, branch, optLevel, backend)`
6. `runCausalBisect(capsuleId, failedBranch)`
7. `forkBranch(capsuleId, fromNodeId, newBranchName, mutationJson)`

This enables **ChronoDAG Studio** (`web/`) to deploy onto static hosting (GitHub Pages) with **zero backend servers**, guaranteeing that sensitive proprietary source code and `.atrace` prompts dropped into the browser **never leave the user's local machine**.

---

## 8. End-to-End Complexity Summary

| Operation | Naive Baseline | ChronoDAG Algorithm | Time Complexity | Space / I/O Complexity |
| :--- | :--- | :--- | :--- | :--- |
| **Workspace Snapshot** | Full directory copy | SHA-256 CAS + Merkle CoW | $O(\text{bytes scanned})$ | $O(\text{changed blobs only})$ |
| **Workspace Diff (`diffFS`)** | Full tree file-by-file diff | Merkle hash subtree pruning | $O(|\Delta| \cdot D \cdot B + \text{Myers}(\Delta))$ | $O(|\Delta|)$ |
| **Branch Fork (`fork`)** | Full trace & repo clone | DAG parent pointer + CoW `fsTreeHash` | $O(1)$ metadata / $O(|T_{\text{tail}}|)$ sim | $O(1)$ shared prefix |
| **Deterministic Replay** | Live LLM API re-run | Timeline step matcher + local SSE tap | $O(1)$ per step | **$0$ network tokens** |
| **KV-Cache Audit (`xray`)** | Manual log inspection | Block Radix Tree + Leaf-First LRU + LCP | $O(\sum_{t=1}^N L_t)$ | $O(\min(\sum L_t / B,\ C_{\max}))$ |
| **Context Compilation (`compile`)** | Ad-hoc sliding window | Context IR Def-Use Liveness + Paging | $O(M \log M + \sum L_t)$ | $O(\sum L_t)$ |
| **Root-Cause Localization (`bisect`)** | Linear step-by-step replay | Temporal Bisect + `ddmin` | $O(\log_2 N + |\mathcal{C}^*| \log_2 m)$ | $O(|\Delta|)$ rollback I/O |
