# ChronoDAG Engineering & KV-Cache Guardrails

When working on autonomous AI agent pipelines, MCP integrations, or `.atrace` incident traces in a workspace where ChronoDAG is enabled:

1. **Preserve KV-Cache Prefix Stability**: Never inject volatile timestamps (ISO-8601, Unix epochs), random UUIDs, or request nonces into static system prompts or leading system messages. Sink dynamic runtime metadata to the tail of the latest active user/tool message.
2. **Canonicalize MCP Tool Schemas**: Always sort dynamically discovered MCP tool definitions lexicographically by tool name and sort JSON schema property keys deterministically before serialization.
3. **Avoid Naive Sliding-Window Context Truncation**: Prefer `ContextCC` `-O1` (lossless prefix hoisting), `-O2` (dead-read elimination & failed-loop folding), or `-O3` (epoch-quantized virtual paging) over per-turn head eviction that invalidates every downstream KV block.
4. **Prefer Zero-Token Replay & Causal Bisect**: When reproducing multi-step agent failures from an `.atrace` capsule, invoke `chronodag_bisect` and `chronodag_diff` before burning live LLM tokens.
