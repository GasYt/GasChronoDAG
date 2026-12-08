# Contributing to ChronoDAG

Thank you for your interest in contributing to **ChronoDAG** — the deterministic time-travel debugger, counterfactual multiverse engine, and KV-Cache context compiler for autonomous AI agents.

This guide outlines our repository architecture, build invariants, testing expectations, and contribution workflow.

---

## 1. Repository Layout & Ownership Boundaries

```text
chronodag/
├── core/                       # Zero-CGO Pure Go Engine (CLI + WASM target)
│   ├── pkg/schema/             # Canonical Capsule, DAG, LLM, MCP & FS Diff types
│   ├── internal/cas/           # SHA-256 content-addressed gzip blob store
│   ├── internal/merkle/        # POSIX-normalized Merkle tree CoW & unified diff
│   ├── internal/dag/           # Multiverse DAG state machine & branch fork/diff
│   ├── internal/atrace/        # Binary .atrace ("CDAG\x01") encoder/decoder
│   ├── internal/kvcache/       # Subword tokenizer & 4-backend Radix KV simulator
│   ├── internal/compiler/      # ContextCC IR & O0-O3 optimization passes
│   ├── internal/bisect/        # O(log N) Temporal Bisect + ddmin + CRS scorer
│   ├── internal/proxy/         # HTTP/SSE transparent LLM Record/Replay/Fork gateway
│   ├── internal/mcp/           # JSON-RPC 2.0 MCP stdio/HTTP interceptor
│   ├── cmd/chronodag/          # Native CLI binary entrypoint
│   └── cmd/wasm/               # Browser WebAssembly bridge (window.ChronoDAG)
├── web/                        # ChronoDAG Studio (React 19 + TypeScript + Vite)
├── sdk/python/                 # Zero-dependency Python SDK & E2E proxy pytest suite
├── benchmarks/                 # Reproducible empirical benchmark harness & results
├── docs/                       # .atrace RFC spec, Architecture whitepaper & assets
└── scripts/                    # Cross-stack build & verification automation
```

---

## 2. Prerequisites

- **Go**: `1.26+` (pure Go; CGO is strictly disabled/unnecessary)
- **Node.js**: `20+` (`24.x` recommended) with `npm`
- **Python**: `3.10+` (`3.12` recommended) with `pytest` (`pip install pytest`)

---

## 3. Architectural Invariants (Must Read Before Submitting PRs)

To ensure deterministic cross-platform `.atrace` capsules and zero-backend in-browser WebAssembly execution, every contribution **MUST** preserve four invariants:

1. **WASM Purity in Shared Engine Packages**:
   Packages compiled into `core/cmd/wasm` (`pkg/schema`, `internal/cas`, `internal/merkle`, `internal/dag`, `internal/atrace`, `internal/kvcache`, `internal/compiler`, `internal/bisect`) **MUST NOT** import `os/exec` or rely on OS-specific syscalls that fail under `GOOS=js GOARCH=wasm`. Keep shell execution strictly isolated inside CLI-only wrappers (`core/cmd/chronodag`).
2. **Cross-OS Merkle Determinism**:
   All workspace-relative paths inside Merkle tree nodes and `FSDiffEntry` records **MUST** be normalized with forward slashes (`filepath.ToSlash`) and sorted lexicographically before SHA-256 hashing. Creating an `.atrace` capsule on Windows and opening it on Linux, macOS, or Browser WASM must produce bit-identical Merkle root hashes.
3. **Zero Mandatory External Runtime Dependencies in Python SDK**:
   `sdk/python/chronodag` relies purely on the Python standard library so it can be dropped into any agent environment without version conflicts (`pydantic`, `httpx`, or `protobuf` version clashes).
4. **Empirical Integrity in Benchmarks**:
   Never hardcode or extrapolate numbers in `benchmarks/RESULTS.md` or `README.md`. Every reported metric must come directly from running `python benchmarks/run_benchmarks.py` against a compiled `chronodag` binary.

---

## 4. Building & Running Full Verification Locally

### Windows (PowerShell)

Run the one-click full-stack build and test script from the repository root:

```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\build.ps1
```

This script sequentially:
1. Compiles `bin/chronodag.exe` from `core/cmd/chronodag`;
2. Compiles `web/public/wasm/chronodag.wasm` (`GOOS=js GOARCH=wasm`) and copies `wasm_exec.js` from your Go toolchain;
3. Generates the canonical `.atrace` incident capsules into `core/examples/fixtures/` and `web/public/capsules/`;
4. Builds the static production bundle of ChronoDAG Studio (`web/dist/`);
5. Runs `go test -v -race ./...` and `python -m pytest -v`.

### Linux / macOS

```bash
# 1. Go Engine & Race Detector
(cd core && go test -v -race ./... && go build -o ../bin/chronodag ./cmd/chronodag)

# 2. WebAssembly Target
(cd core && GOOS=js GOARCH=wasm go build -o ../web/public/wasm/chronodag.wasm ./cmd/wasm)
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" web/public/wasm/wasm_exec.js

# 3. Generate Demo Capsules
./bin/chronodag demo

# 4. Web Studio Build
(cd web && npm ci && npm run build)

# 5. Python SDK Integration Tests
(cd sdk/python && python3 -m pytest -v)
```

---

## 5. Extending ChronoDAG

### Adding a New `ContextCC` Optimization Pass
1. Implement the pass over the `Context IR` Def-Use graph in `core/internal/compiler/`.
2. Register the pass in the optimization pipeline (`O1` for lossless prefix canonicalization, `O2` for dead-context / failed-loop elimination, `O3` for virtual CAS page swapping).
3. Verify prefix-hash stability and token savings using table-driven tests in `core/internal/compiler/*_test.go`.
4. Ensure WASM `compileContext` exposes the pass diff so Godbolt view in ChronoDAG Studio renders it automatically.

### Adding a New Provider KV-Cache Cost & Alignment Policy
1. Add the policy definition (block size, minimum cacheable prefix tokens, write surcharge, cached read discount, TTL/LRU capacity, and TTFT per-1K-token slope) in `core/internal/kvcache/`.
2. Add unit tests covering cache hit, below-threshold miss, and mid-prefix bust localization.
3. Re-run `python benchmarks/run_benchmarks.py` to verify all policy matrices.

---

## 6. Pull Request Checklist

- [ ] `go vet ./...` and `go test -v -race ./...` pass with zero data races.
- [ ] `GOOS=js GOARCH=wasm go build ./cmd/wasm` succeeds cleanly.
- [ ] `npm run build` inside `web/` completes with zero TypeScript or Vite warnings/errors.
- [ ] `python -m pytest -v` inside `sdk/python/` passes end-to-end.
- [ ] New `.atrace` fields maintain backward compatibility or document version changes in `docs/SPEC_ATRACE.md`.

---

## 7. License

By contributing to ChronoDAG, you agree that your contributions will be licensed under the [Apache License, Version 2.0](./LICENSE).
