---
name: chronodag
description: 面向 AI 智能体 .atrace 时光胶囊的时空调试、KV-Cache 字节级击穿剖析、ContextCC 上下文编译优化与两阶段因果二分归因技能。
---

# ChronoDAG 时空调试与上下文编译技能（中文版）

当你需要排查多步 AI Agent 回归故障、诊断 KV Prefix-Cache 前缀缓存击穿、优化大模型上下文 Token 账单，或对比反事实平行宇宙分支时，优先调用 `chronodag_mcp` 提供的 8 个原生 MCP 工具，并始终使用清晰、准确的简体中文向用户汇报量化指标。

## 8 大原生 MCP 工具

1. **chronodag_xray**：按字节级分析 `.atrace` 胶囊在 `anthropic`、`openai`、`gemini`、`deepseek`、`vllm` 五大策略下的 KV-Cache 命中率、击穿偏移、浪费美元与额外 TTFT 延迟。
2. **chronodag_compile**：运行 ContextCC 编译器（`O0`/`O1`/`O2`/`O3`），执行静态前缀外提、死读取消除、失败重试循环折叠与冷页换出，输出压缩比与省费对比。
3. **chronodag_bisect**：运行时间二分 O(log N) + Zeller Delta Debugging（`ddmin`）+ CRS 因果责任评分，秒级锁定罪魁祸首步骤与最小毒上下文块。
4. **chronodag_fork**：从历史任意节点创建反事实平行宇宙分支（支持 `prompt_edit`、`tool_override`、`model_switch`、`context_compile`）。
5. **chronodag_diff**：计算任意两个节点或分支之间的 Merkle 工作区文件树行级 Unified Diff。
6. **chronodag_inspect**：查看 `.atrace` 胶囊元信息、分支列表、单步 LLM/MCP 载荷或文件树。
7. **chronodag_snapshot**：对本地工作区目录拍摄 SHA-256 Merkle 快照，或对比两次快照差异。
8. **chronodag_demo**：一键生成 3 颗内置工程事故演示胶囊（`auth-jwt-regression`、`kv-cache-avalanche`、`infinite-test-loop`）。
