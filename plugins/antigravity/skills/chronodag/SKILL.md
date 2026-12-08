---
name: chronodag
description: Time-travel debug AI agent `.atrace` capsules, diagnose byte-exact KV-Cache prefix busts across Anthropic/OpenAI/Gemini/DeepSeek/vLLM, optimize prompts with ContextCC (-O0..-O3), run O(log N) Causal Bisect + ddmin, fork counterfactual timelines, and compute Merkle workspace diffs via the `chronodag_mcp` server.
---

# ChronoDAG Agent Debugging & KV-Cache Optimization Skill

Use the `chronodag_mcp` MCP tools whenever inspecting `.atrace` capsules, auditing prompt caching efficiency, diagnosing multi-step agent regressions, or capturing Merkle workspace snapshots.

## Available MCP Tools (`chronodag_mcp`)

| Tool | Purpose | Key Arguments |
| :--- | :--- | :--- |
| `chronodag_inspect` | Summarize capsule metadata, branches, timeline, node payload, and optional files | `capsule_path`, `branch?`, `node_id?`, `include_files?` |
| `chronodag_xray` | Byte-exact KV-Cache prefix hit/miss & bust forensics | `capsule_path`, `branch?`, `backend` (`anthropic`\|`openai`\|`gemini`\|`deepseek`\|`vllm`) |
| `chronodag_compile` | Compile context with `ContextCC` (`-O0`..`-O3`) and compute savings | `capsule_path`, `opt_level` (`O0`..`O3`), `backend`, `branch?` |
| `chronodag_bisect` | Two-phase Temporal Binary Search + Zeller `ddmin` + CRS ranking | `capsule_path`, `branch?` |
| `chronodag_fork` | Fork a counterfactual branch from a historical node with optional mutation | `capsule_path`, `from_node_id`, `new_branch`, `mutation_kind?`, `target?`, `before?`, `after?`, `output_path?` |
| `chronodag_diff` | Subtree-pruning Merkle FS diff between nodes or two parallel branches | `capsule_path`, `branch_a?`, `branch_b?`, `node_a?`, `node_b?` |
| `chronodag_snapshot` | Capture or diff a POSIX-normalized Merkle snapshot of a local directory | `dir`, `compare_dir?`, `include_files?` |
| `chronodag_demo` | Generate the 3 canonical real-world incident `.atrace` capsules | `output_dir` |

## Recommended Diagnostic Workflow

1. **Triage**: Run `chronodag_inspect` to enumerate branches, step counts, and failed timelines.
2. **Isolate Root Cause**: Run `chronodag_bisect` on any failed branch to pinpoint `culpritStep`, `culpritNodeID`, and `minimalPoisonBlocks` in $O(\log_2 N)$ probes.
3. **Audit & Stabilize KV-Cache**: Run `chronodag_xray` across the user's target backend (`anthropic`, `openai`, `gemini`, `deepseek`, or `vllm`), then compare `chronodag_compile` at `O1` (lossless prefix hoisting) vs `O2`/`O3` (dead-read elimination, failed-loop folding, epoch-quantized paging).
4. **Verify Counterfactual Fix**: Use `chronodag_fork` from `culpritStep - 1` with a `prompt_edit` or `tool_override` mutation and inspect workspace changes with `chronodag_diff`.
