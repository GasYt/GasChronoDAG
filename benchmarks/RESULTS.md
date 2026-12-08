# ChronoDAG Empirical Benchmark Results

> **Generated**: `2026-12-08T15:51:24.227328Z` · **Host**: `Windows 11 (AMD64)` · **Go Binary**: `chronodag.exe` · **Python**: `3.12.10`
>
> **Reproducibility**: All numbers below are 100% empirically measured by executing `python benchmarks/run_benchmarks.py` against the compiled native `chronodag` executable. Raw telemetry is persisted in [`benchmarks/results.json`](./results.json).

---

## (a) Merkle CoW Snapshot Latency & Incremental Compression Ratio

- **Workload**: Real temporary repository containing **500 Go source files** across 10 packages (527.83 KB baseline), driven end-to-end through `chronodag wrap` for **100 incremental steps** (3 modified files per step).

| Metric | Measured Value |
| :--- | ---: |
| Baseline Single Workspace Size (500 files) | `527.83 KB` |
| Naive 100-Step Full-Copy Disk Volume | `51.96 MB` |
| **ChronoDAG `.atrace` Archive Size (SHA-256 CAS + Gzip)** | **`666.73 KB`** |
| **Incremental Compression Ratio / Storage Saved** | **`79.81x` (`98.75%` saved)** |
| Unique Deduplicated CAS Blobs Stored | `1115` |
| **Per-Step Merkle Snapshot Latency (P50 / P95 / P99)** | **`113.20 ms` / `145.04 ms` / `159.15 ms`** |
| Subtree-Pruning `chronodag diff` (Step 1 -> Step 100, 297 changed files, P50) | `45.37 ms` |

---

## (b) HTTP/SSE Transparent Proxy P50 / P95 / P99 Forwarding Overhead

- **Workload**: `120` measured requests per transport mode (after `15` warmup requests) against an in-process localhost Mock LLM server (`HTTP/1.1` JSON & chunked `text/event-stream` SSE).

| Transport & Mode | P50 Latency | P95 Latency | P99 Latency | Net Proxy Overhead (P50 / P99) |
| :--- | ---: | ---: | ---: | ---: |
| Direct Localhost Mock LLM (HTTP JSON) | `0.951 ms` | `15.550 ms` | `24.872 ms` | *baseline* |
| **ChronoDAG `RECORD` Proxy (HTTP JSON)** | **`1.655 ms`** | `25.668 ms` | **`26.563 ms`** | **`+0.704 ms` / `+1.691 ms`** |
| Direct Localhost Mock LLM (Streaming SSE) | `0.967 ms` | `22.679 ms` | `25.714 ms` | *baseline* |
| **ChronoDAG `RECORD` Proxy (Streaming SSE)** | **`1.688 ms`** | `21.713 ms` | **`26.782 ms`** | **`+0.721 ms` / `+1.068 ms`** |
| **ChronoDAG `REPLAY` Proxy (0-Token Offline)** | **`1.306 ms`** | `15.595 ms` | **`15.854 ms`** | **`0` upstream calls / `$0.00`** |

---

## (c) `ContextCC` (`-O0` / `-O1` / `-O2` / `-O3`) Across 4 Backend KV-Cache Policies

Highlights across 48 real `chronodag compile` runs: Peak KV Hit Rate **`87.7%`** · Peak Token Reduction **`51.8%`** · Peak Cost Savings **`78.7%`** · Peak TTFT Speedup **`3.78x`**.

### Capsule: `auth-jwt-regression.atrace`

| Backend Policy | Opt Level | KV Hit Rate | Input Tokens | Token Reduction | Total Cost (USD) | Cost Savings | Total TTFT | TTFT Speedup |
| :--- | :---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `anthropic` | `-O0` | `73.2%` | `62,297` | `-0.0%` | `$0.07566` | `-0.0%` | `2050.9 ms` | `1.00x` |
| `anthropic` | `-O1` | `81.4%` | `62,432` | `-0.0%` | `$0.05816` | `-23.1%` | `1758.7 ms` | `1.17x` |
| `anthropic` | `-O2` | `71.3%` | `52,214` | `-16.2%` | `$0.06654` | `-12.1%` | `1897.4 ms` | `1.08x` |
| `anthropic` | `-O3` | `66.8%` | `44,485` | `-28.6%` | `$0.06374` | `-15.8%` | `1847.0 ms` | `1.11x` |
| `openai` | `-O0` | `73.2%` | `62,297` | `-0.0%` | `$0.09878` | `-0.0%` | `1605.0 ms` | `1.00x` |
| `openai` | `-O1` | `81.4%` | `62,432` | `-0.0%` | `$0.09256` | `-6.3%` | `1392.5 ms` | `1.15x` |
| `openai` | `-O2` | `71.3%` | `52,214` | `-16.2%` | `$0.08397` | `-15.0%` | `1493.4 ms` | `1.07x` |
| `openai` | `-O3` | `66.8%` | `44,485` | `-28.6%` | `$0.07409` | `-25.0%` | `1456.7 ms` | `1.10x` |
| `gemini` | `-O0` | `71.9%` | `62,297` | `-0.0%` | `$0.03587` | `-0.0%` | `1366.2 ms` | `1.00x` |
| `gemini` | `-O1` | `80.0%` | `62,432` | `-0.0%` | `$0.03124` | `-12.9%` | `1203.4 ms` | `1.14x` |
| `gemini` | `-O2` | `69.1%` | `52,214` | `-16.2%` | `$0.03143` | `-12.4%` | `1291.1 ms` | `1.06x` |
| `gemini` | `-O3` | `64.5%` | `44,485` | `-28.6%` | `$0.02873` | `-19.9%` | `1258.1 ms` | `1.09x` |
| `vllm` | `-O0` | `74.2%` | `62,297` | `-0.0%` | `$0.01653` | `-0.0%` | `2096.7 ms` | `1.00x` |
| `vllm` | `-O1` | `82.5%` | `62,432` | `-0.0%` | `$0.01286` | `-22.2%` | `1671.6 ms` | `1.25x` |
| `vllm` | `-O2` | `72.8%` | `52,214` | `-16.2%` | `$0.01439` | `-13.0%` | `1865.4 ms` | `1.12x` |
| `vllm` | `-O3` | `68.5%` | `44,485` | `-28.6%` | `$0.01363` | `-17.6%` | `1790.8 ms` | `1.17x` |

### Capsule: `kv-cache-avalanche.atrace`

| Backend Policy | Opt Level | KV Hit Rate | Input Tokens | Token Reduction | Total Cost (USD) | Cost Savings | Total TTFT | TTFT Speedup |
| :--- | :---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `anthropic` | `-O0` | `0.0%` | `35,936` | `-0.0%` | `$0.13402` | `-0.0%` | `2918.0 ms` | `1.00x` |
| `anthropic` | `-O1` | `85.3%` | `36,314` | `-0.0%` | `$0.02857` | `-78.7%` | `1167.0 ms` | `2.50x` |
| `anthropic` | `-O2` | `81.2%` | `34,379` | `-4.3%` | `$0.03202` | `-76.1%` | `1222.0 ms` | `2.39x` |
| `anthropic` | `-O3` | `79.5%` | `33,329` | `-7.2%` | `$0.03286` | `-75.5%` | `1237.1 ms` | `2.36x` |
| `openai` | `-O0` | `0.0%` | `35,936` | `-0.0%` | `$0.08984` | `-0.0%` | `2221.4 ms` | `1.00x` |
| `openai` | `-O1` | `85.3%` | `36,314` | `-0.0%` | `$0.05207` | `-42.0%` | `948.0 ms` | `2.34x` |
| `openai` | `-O2` | `81.2%` | `34,379` | `-4.3%` | `$0.05107` | `-43.2%` | `988.0 ms` | `2.25x` |
| `openai` | `-O3` | `79.5%` | `33,329` | `-7.2%` | `$0.05020` | `-44.1%` | `999.0 ms` | `2.22x` |
| `gemini` | `-O0` | `0.0%` | `35,936` | `-0.0%` | `$0.04492` | `-0.0%` | `1815.4 ms` | `1.00x` |
| `gemini` | `-O1` | `83.2%` | `36,314` | `-0.0%` | `$0.01707` | `-62.0%` | `840.0 ms` | `2.16x` |
| `gemini` | `-O2` | `78.9%` | `34,379` | `-4.3%` | `$0.01753` | `-61.0%` | `871.4 ms` | `2.08x` |
| `gemini` | `-O3` | `76.8%` | `33,329` | `-7.2%` | `$0.01766` | `-60.7%` | `884.2 ms` | `2.05x` |
| `vllm` | `-O0` | `4.0%` | `35,936` | `-0.0%` | `$0.02770` | `-0.0%` | `3397.6 ms` | `1.00x` |
| `vllm` | `-O1` | `87.7%` | `36,314` | `-0.0%` | `$0.00611` | `-77.9%` | `898.6 ms` | `3.78x` |
| `vllm` | `-O2` | `83.5%` | `34,379` | `-4.3%` | `$0.00684` | `-75.3%` | `985.4 ms` | `3.45x` |
| `vllm` | `-O3` | `82.2%` | `33,329` | `-7.2%` | `$0.00694` | `-74.9%` | `999.2 ms` | `3.40x` |

### Capsule: `infinite-test-loop.atrace`

| Backend Policy | Opt Level | KV Hit Rate | Input Tokens | Token Reduction | Total Cost (USD) | Cost Savings | Total TTFT | TTFT Speedup |
| :--- | :---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `anthropic` | `-O0` | `86.0%` | `71,431` | `-0.0%` | `$0.05532` | `-0.0%` | `1568.4 ms` | `1.00x` |
| `anthropic` | `-O1` | `86.0%` | `71,431` | `-0.0%` | `$0.05532` | `-0.0%` | `1568.4 ms` | `1.00x` |
| `anthropic` | `-O2` | `70.3%` | `35,142` | `-50.8%` | `$0.04621` | `-16.5%` | `1405.0 ms` | `1.12x` |
| `anthropic` | `-O3` | `68.3%` | `34,464` | `-51.8%` | `$0.04758` | `-14.0%` | `1428.7 ms` | `1.10x` |
| `openai` | `-O0` | `86.0%` | `71,431` | `-0.0%` | `$0.10178` | `-0.0%` | `1232.9 ms` | `1.00x` |
| `openai` | `-O1` | `86.0%` | `71,431` | `-0.0%` | `$0.10178` | `-0.0%` | `1232.9 ms` | `1.00x` |
| `openai` | `-O2` | `70.3%` | `35,142` | `-50.8%` | `$0.05697` | `-44.0%` | `1114.0 ms` | `1.11x` |
| `openai` | `-O3` | `68.3%` | `34,464` | `-51.8%` | `$0.05672` | `-44.3%` | `1131.2 ms` | `1.09x` |
| `gemini` | `-O0` | `85.3%` | `71,431` | `-0.0%` | `$0.03217` | `-0.0%` | `1050.4 ms` | `1.00x` |
| `gemini` | `-O1` | `85.3%` | `71,431` | `-0.0%` | `$0.03217` | `-0.0%` | `1050.4 ms` | `1.00x` |
| `gemini` | `-O2` | `68.5%` | `35,142` | `-50.8%` | `$0.02137` | `-33.6%` | `961.3 ms` | `1.09x` |
| `gemini` | `-O3` | `66.1%` | `34,464` | `-51.8%` | `$0.02172` | `-32.5%` | `979.0 ms` | `1.07x` |
| `vllm` | `-O0` | `75.4%` | `71,431` | `-0.0%` | `$0.01838` | `-0.0%` | `2241.1 ms` | `1.00x` |
| `vllm` | `-O1` | `75.4%` | `71,431` | `-0.0%` | `$0.01838` | `-0.0%` | `2241.1 ms` | `1.00x` |
| `vllm` | `-O2` | `71.3%` | `35,142` | `-50.8%` | `$0.01007` | `-45.2%` | `1340.7 ms` | `1.67x` |
| `vllm` | `-O3` | `69.6%` | `34,464` | `-51.8%` | `$0.01030` | `-44.0%` | `1368.4 ms` | `1.64x` |

---

## (d) Causal Bisect Convergence Steps & Top-1 Localization Accuracy

- **Ground-Truth Top-1 Accuracy**: **`100.0%`** across `4` ground-truth traces · **Average Speedup vs. Linear Scan**: **`8.73x`**.

| Trace Capsule | Steps ($N$) | Binary Probes | $\lceil \log_2 N \rceil$ | Speedup vs Linear | Localized Step | Expected Step | Top-1 Exact | `ddmin` Poison Blocks | Top-1 / Top-2 CRS | CLI Latency |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | :---: | ---: | :---: | ---: |
| `auth-jwt-regression.atrace` | `32` | **`5`** | `5` | **`6.40x`** | `step 19` | `step 19` | **PASS** | `1` | `1.000` / `0.480` | `24.2 ms` |
| `kv-cache-avalanche.atrace` | `28` | **`4`** | `5` | **`7.00x`** | `step 1` | `step 1` | **PASS** | `1` | `1.000` / `0.391` | `20.3 ms` |
| `infinite-test-loop.atrace` | `24` | **`4`** | `5` | **`6.00x`** | `step 7` | `step 7` | **PASS** | `1` | `1.000` / `0.408` | `23.1 ms` |
| `synthetic-scale-N16.atrace` | `16` | **`4`** | `4` | **`4.00x`** | `step 11` | `step 11` | **PASS** | `1` | `1.000` / `0.391` | `25.4 ms` |
| `synthetic-scale-N64.atrace` | `64` | **`6`** | `6` | **`10.67x`** | `step 41` | `step 41` | **PASS** | `1` | `1.000` / `0.391` | `26.2 ms` |
| `synthetic-scale-N128.atrace` | `128` | **`7`** | `7` | **`18.29x`** | `step 83` | `step 83` | **PASS** | `1` | `1.000` / `0.391` | `26.5 ms` |
