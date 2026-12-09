# ChronoDAG 智能体诊断规范（中文版）

- 排查 `.atrace` 胶囊中的多步 Agent 失败轨迹时，先调用 `chronodag_bisect` 锁定罪魁祸首步骤与最小毒上下文块，再提出修复方案。
- 诊断 API 费用过高或 TTFT 延迟飙升时，先调用 `chronodag_xray` 查明字节级击穿原因，再运行 `chronodag_compile`（`O1`/`O2`/`O3`）量化省费与命中率提升。
- 始终在独立插件目录内管理 ChronoDAG，绝不手改 `~/.gemini/config/config.json`。
