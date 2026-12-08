# ChronoDAG 源码精讲、大厂 AI Infra 面试深挖宝典、简历/SOP 模板与开源宣发包

> 本文档专为 ChronoDAG 项目作者本人打造，覆盖 **逐模块源码级架构精讲**、**20 道大厂 AI Infra / Systems 高频深挖面试题与满分答法**、**中英文 STAR 简历与 MSc/PhD 申请 SOP 技术段落**，以及 **Show HN / Reddit / X / V2EX 首发热推宣发文案包**。

---

## 第一部分：逐模块源码架构精讲（吃透每一行核心设计）

在面试或学术答辩中，最能拉开差距的不是复述宏观概念，而是能随口报出**精确文件路径、核心数据结构、时间/空间复杂度与工程取舍（Trade-offs）**。以下是 ChronoDAG 全栈 11 个核心模块的源码地图：

### 1. 跨端共享数据契约：`core/pkg/schema/types.go`
- **核心设计**：零外部依赖纯 Go 标准库结构体定义（`Capsule`, `Branch`, `ExecutionNode`, `LLMSnapshot`, `ToolDef`, `Message`, `ToolCall`, `MCPPayload`, `MutationSpec`, `AssertionResult`, `FSDiffEntry`）。
- **工程亮点**：
  - 全链路 JSON Tag 统一使用与 WebAssembly 前端契约严丝合缝的 `lowerCamelCase`（如 `rootNodeID`, `headNodeID`, `fsTreeHash`, `ttftMs`, `costUSD`），消除前后端胶水转换层；
  - 为每个核心结构体实现深拷贝 `.Clone()` 方法，保证反事实分叉（Fork）和上下文编译（ContextCC）过程中绝对不会产生共享切片或 Map 指针污染。

### 2. 双模 SHA-256 内容寻址存储：`core/internal/cas/store.go`
- **核心接口**：`Store`（`Put`, `Get`, `Has`, `Delete`, `Hashes`, `ExportBlobs`, `ImportBlobs`, `Stats`），统一抽象内存与持久化磁盘两种实现。
- **核心数据结构与取舍**：
  - `MemoryStore`：`sync.RWMutex` + `map[string]memEntry`（可选 `gzip.BestSpeed` 透明压缩），专为浏览器 WASM 沙箱与高频回放优化；
  - `DiskStore`：对标 Git Loose Objects 采用两级前缀分片 `<root>/objects/<hash[0:2]>/<hash[2:64]>`，防止单目录百万文件引发 `ext4`/`NTFS` 目录索引退化；
  - **1 字节显式编码标志头**（`0x00=raw`, `0x01=gzip`）：避免用户仓库里本身就是 `.gz` 文件（开头恰为 `0x1f 0x8b`）时发生解压误判；
  - **端到端防静默损坏**：所有写入先写同目录 `.tmp-*` 再原子 `os.Rename`，每次 `Get(hash)` 解压后重新计算 `SHA256(raw)` 与寻址键比对，拦截磁盘位翻转。

### 3. 分层 Merkle CoW 文件系统与剪枝 Diff：`core/internal/merkle/merkle.go` & `diff.go`
- **核心数据结构**：`TreeNode{ Format: "chronodag.merkle.tree.v1", Entries: []TreeEntry }`，通过 `Format` 字段实现**域分离（Domain Separation）**，杜绝与用户仓库普通 JSON 文件的哈希碰撞或二义性。
- **跨操作系统确定性保障**：
  - `NormalizeRelPath` 强制将 `\` 替换为 `/`（兼容 Windows 原生与 `GOOS=js GOARCH=wasm`），拦截绝对路径、盘符前缀及 `..` 目录穿越（`ErrPathTraversal`）；
  - 文件权限统一归一化为 `0644`（普通文件）与 `0755`（可执行文件），彻底消除 Windows NTFS 与 Linux POSIX umask 差异；
  - 默认跳过 `.git`、`node_modules`、`.chronodag` 及符号链接（防止目录环与越界读）。
- **核心算法与复杂度**：
  - `DiffTrees` + `diffSubtrees`：由于同层 `Entries` 严格按 `Name` 字典序排列，使用**双指针有序归并**遍历；只要 `oe.Hash == ne.Hash`，直接 **$O(1)$ 剪枝跳过整棵子目录树**！整体树遍历复杂度仅为 $O(|\Delta| \cdot D \cdot B)$（$|\Delta|$ 为变更文件数，$D$ 为目录深度，$B$ 为目录分支因子），而非 $O(F)$ 全盘扫描；
  - `Materialize` 安全回滚：先清理快照外多余脏文件与空目录，对内容与 SHA-256 一致的现有磁盘文件实现**零 I/O 原地跳过**，仅对变化文件执行临时文件原子重命名。

### 4. 多平行宇宙执行 DAG 状态机：`core/internal/dag/dag.go`
- **核心设计**：`Engine` 维护不可变节点的父指针有向无环图（`ParentID` 链），并内置 `visited` 环路检测器（`ErrCycleDetected`）。
- **零成本 Copy-on-Write 状态继承**：`AppendNode` 若未显式改变工作区快照，自动继承 `parent.FSTreeHash`，零额外内存与磁盘开销。
- **核心算法**：
  - `Timeline(branch)`：$O(|T_b|)$ 沿 `HeadNodeID -> ParentID` 回溯并原地反转得到严格因果序；
  - `LCA(nodeA, nodeB)`：$O(|T_A| + |T_B|)$ 双祖先链最长公共前缀定位精确分叉点；
  - `ForkWithCounterfactual`：从任意历史步派生平行宇宙分支，应用 `MutationSpec`（`prompt_edit` / `tool_override` / `model_switch` / `context_compile`），实现零在线 API 消耗的离线推演与 `ComputeBranchDiff` 双宇宙指标 + Merkle 代码全量对比。

### 5. `.atrace` v1 二进制时空胶囊协议：`core/internal/atrace/atrace.go`
- **物理帧布局（Big-Endian）**：`Magic("CDAG\x01", 5B) + Flags(1B) + Reserved(2B) + ManifestLen(4B) + GzipManifest + BlobCount(4B) + SortedBlobEntries([32B Hash + 4B RawSize + 4B CompSize + GzipPayload]) + ArchiveSHA256Trailer(32B)`。
- **确定性与抗攻击工程细节**：
  - `compressDeterministic` 强制锁定 `gzip.Writer.ModTime = Unix(0, 0)` 与 `OS = 255`，保证跨平台编码字节级一致；
  - `decompressBounded` 使用 `io.LimitReader(zr, maxBytes+1)` 严格抵御 Zip Bomb 内存耗尽攻击（Manifest 上限 128 MiB，单 Blob 上限 256 MiB，最大 Blob 数 100 万）；
  - 解码先校验尾部 32 字节整包 SHA-256，再校验每个 Blob 解压长度与独立 SHA-256。

### 6. 四策略块对齐 Radix KV-Cache 剖析引擎：`core/internal/kvcache/`
- **`tokenizer.go`**：零外部依赖确定性子词分词器（对标 `cl100k_base` 粒度：单前导空格粘连词首、驼峰边界拆分、1-3 位数字块、高频英文/代码 BPE 后缀、UTF-8 多字节字符），每个 `Token` 携带精确 `[ByteStart, ByteEnd)` 与 `Section` 分区映射，实现**字节级击穿显微镜**。
- **`policy.go`**：精确建模 4 大推理后端物理参数：
  - `anthropic`：128 tok 块对齐 / 1024 门槛 / 读 90% 折扣（`$0.30/1M`）/ 写 +25% 附加费（`$3.75/1M`）；
  - `openai`：128 tok 块对齐 / 1024 门槛 / 读 50% 折扣（`$1.25/1M`）/ 无写入附加费；
  - `gemini`：256 tok 粗粒度块 / 1024 门槛 / 读 75% 折扣（`$0.3125/1M`）；
  - `vllm`（PagedAttention APC）：16 tok 细粒度物理页 / 384 块本地 HBM 池（6144 tok 上限），真实模拟显存抖动引发的 `CACHE_EVICTION`。
- **`radix.go`**：对标 **SGLang RadixAttention** 实现块级前缀树 + **叶子优先（Leaf-First）LRU 驱逐器**（确保任何驻留块的所有因果祖先块均驻留不断链），并独创**幽灵节点（Ghost Node: `resident=false, evictedStep=s`）保留机制**，精准区分「显存容量驱逐 `CACHE_EVICTION`」与「前缀内容篡改」。
- **`analyzer.go`**：通过 `LCP(prevTokens, currTokens)` 在 $O(L)$ 时间内定位首个分叉字节偏移，归因五大击穿根因（`DYNAMIC_TIMESTAMP` / `TOOL_SCHEMA_REORDER` / `MID_HISTORY_EDIT` / `CACHE_EVICTION` / `BELOW_MIN_THRESHOLD`）并计算 `wastedUSD` 与 `extraTTFTMs`。

### 7. `ContextCC` 上下文优化编译器：`core/internal/compiler/`
- **`ir.go`**：将原始非结构化 `Message[]` 提升为 7 类类型化 `Context IR` 基本块（`StaticSystem`, `ToolSchema`, `FileRead`, `FileWrite`, `ErrorTrace`, `Reasoning`, `UserTurn`），并构建 4 类数据流依赖边（`def-use`, `read-after-write`, `overwrite`, `retry-chain`）。
- **`passes.go` & `compiler.go`**：四级正交编译流水线：
  - **O1 `CanonicalPrefixHoist`**：字典序规范化 MCP/Tools Schema，将 `SystemPrompt` 中的 ISO 时间戳/UUID/Epoch/Nonce 提取为静态占位符并**下沉追加至最后一条活跃消息尾部**，实现 100% 语义无损且跨步前缀字节级冻结；
  - **O2 `DeadReadElimination`**：**反向活跃度分析（Backward Liveness Analysis）**，从尾部倒扫 `seenLatest[resourceKey]`，凡已被后续 `FileWrite(path)` 或更新的 `FileRead(path)` 覆盖的陈旧大块读取（`>24 tokens`），原地折叠为确定性内容寻址墓碑 `[ContextCC::Tombstone ...]`；
  - **O2 `FailedLoopFolding`**：保留末尾最近 2 条活跃上下文不折叠，将已被跨越的连续 `[Reasoning <-> ErrorTrace]` 报错重试死循环原地折叠为紧凑摘要帧（保留槽位对齐与 `toolCallID` 合法性）；
  - **O3 `VirtualPageSwap`**：**KV 感知的分代水位线（Epoch-Quantized, `epochQuantum = 4`, `hotWindowMessages = 4`）冷页换出**——刻意避免每轮滑动窗口（逐轮滑动会每步改变前缀长度引发 KV-Cache 100% 击穿！），改为每积累 4 条冷消息量化推进一次换出水位线，并将 `PageDirectory` 挂在最后一条消息尾部（零前缀侵入）。

### 8. 两阶段因果二分故障定位引擎：`core/internal/bisect/bisect.go`
- **Stage 1（Temporal Binary Search）**：在长度 $N$ 的失败时间线上执行二分搜索，精确收敛步数为 $\lceil \log_2 N \rceil$（如 32 步仅需 5 次探针），支持 WASM 离线因果仿真 Oracle 与 CLI 磁盘 `Materialize` + 外部测试命令 Oracle 双模接入。
- **Stage 2（泛型 Zeller `DDMin[T any]`）**：完整实现 Andreas Zeller 经典的 Delta Debugging 最小化算法（Reduce to subset -> Reduce to complement -> Increase granularity），从候选上下文块中剥离出满足 **1-minimal 性质**的最小致毒子集 `MinimalPoisonBlocks`。
- **Stage 3（Causal Responsibility Score, CRS）**：融合「时间二分收敛核（拉普拉斯衰减）+ `ddmin` 毒块加成 + 反事实通过分支证据权重」，归一化输出 `[0, 1]` 全局因果责任排名。

### 9. 双协议透明代理、MCP 网关、WASM 桥接与 Python SDK
- **双协议代理与 CLI**：`core/internal/proxy/`（HTTP/SSE 零缓冲透传录制、零 Token 本地确定性回放与反事实 Fork 拦截）、`core/internal/mcp/`（JSON-RPC 2.0 stdio/HTTP 录制与按步 Mock/故障注入）、`core/cmd/chronodag/`（原生单文件 CLI）。
- **零后端 WASM Studio**：`core/cmd/wasm/` 导出 `window.ChronoDAG` 7 个带 `defer recover()` 保护的同步 JSON 接口，`web/` 基于 React 19 + TypeScript + Vite（`base: './'`）实现纯静态部署，用户本地拖拽 `.atrace` 永不上传云端。
- **零依赖 Python SDK**：`sdk/python/chronodag/` 仅用标准库实现 `ChronoSession`、`@trace`（基于 `contextvars` 兼容 sync/async 嵌套）、`inject_proxy_env`、纯 Python `.atrace` 二进制编解码器（`atrace.py`）、`ChronoCLI` 与 OpenAI/Anthropic/Gemini/MCP 适配器。

---

## 第二部分：20 道大厂 AI Infra / Systems 高频深挖面试题与满分级回答思路

### Q1. 为什么给 System Prompt 里加一个「当前时间（Current Timestamp）」会导致 Agent 费用暴涨 5~10 倍？底层 GPU 显存里发生了什么？
- **考察意图**：检验对 Transformer Causal Self-Attention 与 KV-Cache 前缀复用物理机制的深刻理解。
- **满分答法**：
  1. 在自回归 Transformer 的因果掩码（Causal Mask）下，位置 $t$ 的 Key/Value 向量 $K_t, V_t$ 是位置 $0 \dots t$ 所有前置 Token 隐状态的非线性函数；
  2. 一旦位于 Prompt 开头（如第 40 个 Token）的动态时间戳变化哪怕 1 个字节，该 Token 所在的物理块（如 Anthropic/OpenAI 128-token 块、vLLM 16-token 块）及其**之后所有数万个历史对话 Token**的块链式哈希全部失效；
  3. 推理引擎被迫丢弃整条前缀 KV-Cache，重新对数万 Token 执行 $O(L^2)$ Attention Prefill 矩阵计算：不仅 TTFT 从几十毫秒飙升至数秒，而且在 Anthropic 计费模型下，原本 `$0.30/1M` 的缓存读退化为 `$3.75/1M` 的缓存写（单步贵 **12.5 倍**！）；
  4. **ChronoDAG 解法**：`kvcache` 引擎通过 Token 字节区间映射精确定位到字节级击穿偏移（`DYNAMIC_TIMESTAMP`），`ContextCC -O1` 的 `CanonicalPrefixHoist` 将时间戳替换为 `<STATIC_TIMESTAMP>` 并把真实时间下沉到**最后一条活跃消息尾部**，前缀 100% 字节级冻结，同时模型依然能读到最新时间。

### Q2. 为什么多 MCP Server 场景下，工具列表没变但 KV-Cache 命中率仍然会雪崩？
- **考察意图**：考察对工程并发非确定性（Go Map 遍历随机化、异步 MCP `tools/list` 响应乱序）与推理前缀序列化关系的敏锐度。
- **满分答法**：
  - 多个 MCP Server 并发初始化返回工具列表时，若直接按响应到达顺序或哈希表遍历顺序拼入 `tools` 数组，虽然集合语义完全等价，但序列化到模型输入前缀中的字节流顺序每轮都在抖动；
  - `tools` 分区紧贴 `system` 之后、位于整个 `messages` 对话历史之前，它的乱序会像多米诺骨牌一样击穿其后的全部历史对话缓存；
  - ChronoDAG 的 `kvcache/analyzer.go` 通过 `hasSameToolNamesReordered` 精准识别集合相等但顺序漂移的 `TOOL_SCHEMA_REORDER` 根因，`ContextCC -O1` 通过对 `ToolDef.Name` 稳定字典序重排及 `marshalCanonicalMap` 递归键排序彻底根治。

### Q3. 你的 `ContextCC -O3`（VirtualPageSwap）为什么强调「Epoch-Quantized（分代水位线）」而不是像普通 Agent 框架那样用「Sliding Window（滑动窗口）」丢弃最老消息？
- **考察意图**：AI Infra 杀手级深挖题！检验是否真正懂「压缩 Token 数」与「保持 KV-Cache 命中率」之间的博弈。
- **满分答法**：
  - **经典反模式**：普通滑动窗口（如每轮只保留最近 $K$ 条消息）每增加 1 轮对话，就会从历史头部弹掉 1 条旧消息；头部一变，**整个剩余前缀的 Token 位置和块边界全部左移，导致每一轮 KV-Cache 命中率直接跌为 0%！** 省了 10% Token 却付出了 100% 重算成本，费用反而更贵；
  - **ChronoDAG 的 Epoch-Quantized 设计**（`core/internal/compiler/passes.go`）：设定热窗口 `hotWindowMessages = 4` 与量化周期 `epochQuantum = 4`，冷区截断边界 `coldCutoff = (rawCold / 4) * 4` 仅在跨越 4 轮分代边界时阶梯式推进一次，分代内部连续多轮保持前缀完全不变，从而同时享受「显著 Token 缩减」与「高 KV-Cache 命中率」的双重红利；且 `PageDirectory` 目录挂在最后一条消息末尾，做到零前缀侵入。

### Q4. SGLang RadixAttention / vLLM APC 的 Radix Tree 为什么必须用「叶子优先（Leaf-First）LRU 驱逐」而不是普通 Hash Map LRU？
- **考察意图**：考察推理引擎显存块管理核心算法。
- **满分答法**：
  - 普通按块粒度的全局 LRU 可能把某个前缀中间的第 2 块驱逐掉，而第 3、4、5 块仍留在显存里；但在因果注意力中，缺少第 2 块意味着第 3~5 块彻底无法作为连续前缀复用（形成「悬空孤块」），浪费 HBM 显存；
  - 叶子优先 LRU（`core/internal/kvcache/radix.go` 的 `evictIfNeeded` + `findLRULeaf`）维护每个节点的 `residentChildren` 计数，始终只驱逐 `residentChildren == 0` 且 `lastAccessTick` 最小的叶子块，严格保持驻留集合是一棵连通的根子树（Prefix-Closed Property）；
  - **ChronoDAG 额外创新**：驱逐时不物理删除树拓扑，而是保留为 `resident=false, evictedStep=s` 的**幽灵节点（Ghost Node）**，一旦后续步命中幽灵路径，即可 100% 区分这是 GPU HBM 容量不足引发的 `CACHE_EVICTION` 还是 Prompt 本身发生了改动！

### Q5. `ContextCC -O2` 的 `DeadReadElimination`（死读消除）如何借鉴传统编译器活跃度分析？它的健全性（Soundness）边界在哪里？
- **考察意图**：考察编译原理与 LLM 语义边界的严谨思考。
- **满分答法**：
  - **算法**：将每条消息提升为带 `ResourceKey`（归一化文件路径）的 IR 节点，从最新消息向历史方向执行**反向活跃度扫描（Backward Liveness Scan）**，维护 `seenLatest[path]`；若早期 `FileRead(p)` 被后续的 `FileWrite(p)` 或更新的 `FileRead(p)` 覆盖（存在 `overwrite` 边），且原体积大于墓碑阈值（24 tokens），则替换为紧凑内容寻址墓碑 `[ContextCC::Tombstone resource=p sha256=...]`；
  - **健全性边界与取舍**：若任务显式要求「对比文件修改前后的历史版本差异」，死读消除可能会抹掉旧快照原文；因此在 ChronoDAG 中，`-O1` 保证 100% 语义无损，`-O2` 属于显式可选优化且每个墓碑都携带 `sha256` 哈希指针，配合 `.atrace` CAS 池或 `Page-Fault` 工具调用可按需无损还原。

### Q6. `FailedLoopFolding`（失败重试循环折叠）为什么原地替换消息内容而不是直接从 `Messages` 切片里 `delete` 掉这些消息？
- **考察意图**：考察对 OpenAI / Anthropic API 协议严苛约束的实战踩坑经验。
- **满分答法**：
  - OpenAI 与 Anthropic API 严格要求对话角色交替合法且每个 `assistant.tool_calls[id]` 必须紧跟匹配的 `tool(tool_call_id=id)` 响应消息；直接从切片里删除某些历史消息极易触发 `400 Bad Request: tool_call_id mismatch`；
  - ChronoDAG 采用**原地帧折叠（In-Place Frame Folding）**，保留原消息槽位与 `role`/`toolCallID` 结构，将冗长的报错堆栈替换为紧凑确定性摘要帧 `[ContextCC::FoldedFailedLoop ...]`，同时刻意保留末尾最近 2 条活跃上下文不折叠，既 100% 兼容上游协议，又不遮挡模型对当前最新错误的诊断视野。

### Q7. 为什么用两阶段因果二分（Temporal Binary Search + `ddmin`），而不只做时间轴二分？
- **考察意图**：检验对 Agent 故障根因特性的理解（时间维度 vs 上下文空间维度）。
- **满分答法**：
  - 时间轴二分（Stage 1）能在 $\lceil \log_2 N \rceil$ 步内回答 **「什么时候坏的（When）」**（例如第 19 步首次写出错误补丁）；
  - 但第 19 步的 LLM 输入上下文往往长达 20,000+ Token，包含 30 多条历史消息、工具返回和系统指令——只知道第 19 步写坏了，依然不知道是上下文里的**哪一块信息毒害了模型的推理（Why）**；
  - Stage 2 将 Zeller 的 `ddmin` 应用于上下文块集合，在 $O(|\mathcal{C}^*| \log_2 m)$ 次消融测试内剥离出 **1-minimal 最小致毒子集**（例如第 17 步读入的陈旧配置 `legacy_jwt_config`），再结合 CRS 公式将时间与上下文两个正交维度融合排序。

### Q8. 如果 Agent 的错误具有非确定性（Flaky / Temperature > 0），二分搜索和 `ddmin` 会失效吗？如何应对？
- **考察意图**：高阶系统边界追问（非单调谓词 / Flaky Oracle 问题）。
- **满分答法**：
  - 标准二分搜索依赖谓词单调性（$P(v_1)=\text{True}, \dots, P(v_{c-1})=\text{True}, P(v_c)=\text{False}, \dots, P(v_N)=\text{False}$）。若断言本身 Flaky 或 Agent 中途自我修复后又破坏，严格单调性会被打破；
  - 工程应对三板斧：
    1. **录制态确定性锁定**：ChronoDAG 对已录制步骤回放时完全确定性（Zero-Variance Replay），且磁盘状态由 Merkle `FSTreeHash` 精确固定，CLI 测试断言（如 `go test` / `pytest`）本身是确定性的，保证 Stage 1 对工作区代码缺陷严格单调；
    2. **离线多源证据融合**：在 WASM 无命令执行环境下，结合中间 `Assertion` 锚点 + 平行通过分支的反事实 `Mutation.Before` 金标准构造单调转换边界；
    3. **在线 `ddmin` 抗抖动扩展**：生产接入真实 LLM 重试消融时，可引入 `temperature=0` + 多次投票（Majority Voting, $k=3$）与非单调区间回退扫描。

### Q9. 你的 Merkle CoW 文件系统与 Git 的对象模型有什么异同？为什么不直接调用 `git commit` 给每一步打快照？
- **考察意图**：考察系统架构选型判断力（Why not just shell out to Git?）。
- **满分答法**：
  - **为什么不用 `git`**：(1) 调用 `git` 会污染开发者真实的 `.git/index`、reflog、stash 与工作区状态，甚至与 Agent 自己执行的 `git diff`/`git commit` 产生锁冲突（`.git/index.lock`）；(2) 依赖外部 `os/exec("git")` 会彻底摧毁 `GOOS=js GOARCH=wasm` 浏览器零后端能力；(3) 用户可能正在未初始化 Git 的临时目录或子目录运行 Agent；
  - **ChronoDAG Merkle CoW 的优势**：纯 Go 内存/磁盘双模 CAS，自动跳过 `.git` / `node_modules` / `.chronodag`，在单包 `.atrace` 内部实现跨步跨分支共享，通过域分离 JSON `TreeNode` + 有序双指针 `diffSubtrees` 实现 $O(|\Delta| \cdot D \cdot B)$ 剪枝 Diff，且一份代码同时跑在原生 CLI 与浏览器 WASM。

### Q10. Windows 路径用反斜杠 `\` 且文件系统默认大小写不敏感，如何保证 Windows 录制的 `.atrace` 在 Linux CI 和浏览器 WASM 里哈希 100% 一致？
- **考察意图**：考察跨平台底层系统工程细节经验。
- **满分答法**：
  - 三个关键坑点与解法（均已落地在 `core/internal/merkle/merkle.go` 与 `core/internal/atrace/atrace.go`）：
    1. **路径分隔符**：不仅调用 `filepath.ToSlash`，在 `NormalizeRelPath` 里还显式执行 `strings.ReplaceAll(slashed, "\\", "/")`（因为编译到 `js/wasm` 时 `filepath.Separator` 是 `/`，`ToSlash` 不会自动转换来自 Windows 的 `\`！）；
    2. **权限位漂移**：Windows `os.FileInfo.Mode()` 与 Linux `umask` 不同，统一归一化为 `0644` 或 `0755`；
    3. **Gzip 头部元数据漂移**：`atrace.Encode` 显式把 `gzip.Writer.ModTime = Unix(0, 0)` 且 `OS = 255`，保证两台不同操作系统的机器编码出的 `.atrace` 连 SHA-256 校验和都一模一样。

### Q11. 透明 HTTP/SSE 代理拦截流式响应（Server-Sent Events）时，如何做到极低转发延迟（不阻塞首字 TTFT）且不错过任何数据块？
- **考察意图**：考察 Go 网络编程、`http.Flusher` 流式管道与并发背压控制。
- **满分答法**：
  - 绝不能先 `io.ReadAll(resp.Body)` 攒齐整个响应再转发给客户端——那样会把流式 SSE 的 TTFT 退化为整句完成时间（E2E Latency）；
  - ChronoDAG 代理在检测到 `text/event-stream` 时采用**边透传边旁路解析（Zero-Buffering Tee & Flush）**：逐行/逐块从上游读取 `data: {...}` 帧，立刻写入下游 `ResponseWriter` 并调用 `flusher.Flush()`，同时在旁路缓冲区中增量拼装 `ResponseText`、`ToolCalls` 与 Token `usage`，并精确记录收到首个有效内容帧的墙钟时间作为真实 `TTFTMs`。

### Q12. 零 Token 确定性回放（Replay Mode）如何匹配请求？如果 Agent 重构了部分非关键字段（如 `request_id` 或浮点温度格式）怎么办？
- **考察意图**：考察录制-回放系统（Record/Replay）的核心匹配鲁棒性设计。
- **满分答法**：
  - 若粗暴地对整个原始 HTTP Body 做字节级 SHA-256 匹配，只要 SDK 升级加了一个无关 Header 或动态 `stream_options` 就会缓存未命中；
  - ChronoDAG 采用**双层语义匹配策略**：优先按当前分支时间线游标（Sequential Step Cursor + Provider/Model/Canonical Message Fingerprint）匹配，支持容忍非语义传输头差异；在 `FORK` 模式下，分叉点 `forkNodeID` 之前走零 Token 确定性回放，跨越分叉点后立即应用 `MutationSpec` 并无缝切换为上游实时推理或离线反事实推演。

### Q13. 为什么把核心 Go 引擎同时编译到 WebAssembly（`chronodag.wasm`），而不是起一个 Python FastAPI / Node.js 后端给前端供数？
- **考察意图**：考察产品架构眼光、数据隐私与部署运维成本权衡。
- **满分答法**：
  1. **代码与隐私绝对不出域（Zero-Trust Local-First）**：`.atrace` 胶囊包含企业核心源码快照与 Prompt，纯前端 WASM 让用户直接拖拽本地文件在浏览器内存解析，**零数据上传**，满足严苛的企业安全合规；
  2. **单一事实源（Single Source of Truth）**：KV-Cache Radix 仿真、ContextCC 编译器、Merkle Diff 和 Causal Bisect 只有一份 Go 代码，彻底消除「CLI 算一套、前端 JS 仿写一套」导致的逻辑漂移；
  3. **零成本无限弹性分发**：静态打包直推 GitHub Pages，开源用户点开链接 1 秒体验完整 IDE，无需 `docker compose up` 或申请 API Key。

### Q14. Go 编译为 WebAssembly (`GOOS=js GOARCH=wasm`) 有哪些隐藏坑？你是如何避免踩坑的？
- **考察意图**：考察真实 Go WASM 工程落地的踩坑深度。
- **满分答法**：
  1. **Panic 杀死整个 WASM 实例**：Go `syscall/js` 回调中一旦发生未捕获 Panic，整个 Go Runtime 会永久退出，后续所有前端调用报 `Go program has already exited`；因此 `core/cmd/wasm` 的 7 个导出函数全部包裹 `defer recover()` 并统一返回 `{"ok":false,"error":"..."}`；
  2. **阻塞主线程死锁**：在 `js.FuncOf` 同步回调中若误用阻塞 channel 或等待浏览器事件循环会直接死锁；ChronoDAG 将纯计算引擎设计为无外部 I/O 的同步调用，确保单次分析在毫秒级返回；
  3. **编译纯净度隔离**：所有共享核心包严禁引入 `os/exec` 或 CGO 依赖，且 `wasm_exec.js` 严格从当前 `$(go env GOROOT)/lib/wasm/wasm_exec.js` 同步复制（Go 1.24+ 将其从 `misc/wasm` 移至 `lib/wasm`），避免版本错配导致初始化崩溃。

### Q15. `.atrace` 文件怎么防止畸形恶意文件（如 10KB 的压缩包解压出 10GB 内存）打爆服务器或浏览器标签页？
- **考察意图**：考察安全编码与二进制协议健壮性意识。
- **满分答法**：
  - 在 `core/internal/atrace/atrace.go` 中设置四道纵深防线：
    1. **先验完整性**：最小长度检查（48 字节）+ 魔数检查 + 整包尾部 32 字节 SHA-256 校验全部在**任何解压分配之前**执行；
    2. **静态配额上限**：硬性限制 `maxManifestBytes = 128 MiB`、`maxSingleBlobBytes = 256 MiB`、`maxBlobCount = 1,000,000`；
    3. **有界流式解压**：`decompressBounded` 强制用 `io.LimitReader(zr, maxBytes+1)` 读取，超过声明 `RawSize` 或上限立即中止，杜绝 Zip Bomb OOM；
    4. **严格长度与尾字节检查**：解压后断言 `uint32(len(raw)) == rawSize`、`SHA256(raw) == hashRaw`，且解码结束后断言 `offset == payloadEnd` 杜绝尾部隐藏夹带字节。

### Q16. Python SDK 为什么坚持「零外部强制依赖」？`@trace` 装饰器是如何同时支持 `def`、`async def` 与多线程并发的？
- **考察意图**：考察 Python 生态工程品味与并发隔离机制。
- **满分答法**：
  - **零依赖原因**：AI Agent 用户的环境往往深度绑定特定版本的 `pydantic v1/v2`、`httpx`、`openai`、`anthropic` 或 `langchain`；SDK 若强依赖第三方库极易引发依赖地狱。ChronoDAG Python SDK 仅用 `urllib.request`, `subprocess`, `dataclasses`, `contextvars`, `gzip`, `struct` 等标准库即可完整覆盖所有功能；
  - **异步并发隔离**：`sdk/python/chronodag/decorators.py` 使用 Python 标准库 `contextvars.ContextVar`（而非 `threading.local`）存储 `_ACTIVE_SESSION` 和 `_SPAN_STACK`，配合 `inspect.iscoroutinefunction` 自动分派 `async_wrapper` / `sync_wrapper`，在 `asyncio.gather` 多协程并发执行多个子 Agent 工具调用时，每条协程的父子 Span 血缘（`parent_span_id`）依然 100% 隔离不串台！

### Q17. 在多租户或大规模生产集群里部署 ChronoDAG 的 KV-Cache 剖析与 ContextCC 代理，架构上应如何演进？
- **考察意图**：System Design 扩展能力考察（从单机开发工具演进到企业级 AI Gateway）。
- **满分答法**：
  1. **控制面与数据面分离**：数据面采用无状态 Envoy/Go 代理集群执行流式 `-O1`（毫秒级无损前缀规范化）与异步遥测采样，绝不阻塞主推理链路；
  2. **共享对象存储与索引**：将本地 `DiskStore` 替换为 S3/GCS + Redis 热索引存储去重 Blob，`.atrace` Manifest 写入 ClickHouse/Postgres 支持按 `rootCause=DYNAMIC_TIMESTAMP` 实时聚合全公司每日 KV-Cache 浪费榜单（FinOps 监控）；
  3. **会话亲和路由（Prefix-Aware Routing）**：将 ChronoDAG 的 Radix 前缀哈希作为一致性哈希路由键，把相同系统提示词与仓库前缀的 Agent 请求粘滞路由至同一台 vLLM/SGLang 推理节点，将集群级 KV 命中率从局部最优推向全局最优。

### Q18. 为什么你的 `kvcache/tokenizer.go` 要手写一个零依赖确定性子词分词器，而不直接引入 OpenAI 的 `tiktoken` 词表？
- **考察意图**：考察对 WASM 包体积、启动耗时与算法精度权衡的思考。
- **满分答法**：
  - `cl100k_base` / `o200k_base` 原始 BPE 词表文件高达数 MB，编进 WASM 后会显著拖慢网页首屏下载与初始化内存占用，且不同厂商（Claude / Gemini / Llama-3 / GPT-4o）本就使用各自闭源或不同的词表；
  - ChronoDAG 的 `tokenizer.go` 实现了一个启发式对齐 `cl100k_base` 统计分布的纯 Go 子词分词器（约 3.8 字节/Token，支持单空格词首粘连、驼峰标识符拆分、1~3 位数字块、UTF-8 字符），同时额外保留了每个 Token 精确的 `[ByteStart, ByteEnd)` 字节边界——这既保证了 WASM 体积轻盈与亚毫秒级分词速度，又足以精确模拟 16/128/256-token 块对齐行为与字节级击穿显微镜。

### Q19. 在 `ComputeBranchDiff` 中，如何高效对比两个平行宇宙分支的成本差异、行为分叉点和代码差异？
- **考察意图**：考察数据结构组合应用能力。
- **满分答法**：
  - 先通过 `Timeline(A)` 和 `Timeline(B)` 提取两条完整路径，在 $O(\min(|T_A|, |T_B|))$ 内扫描公共前缀找到精确 `LCANodeID` 和 `ForkStep`；
  - 仅对分叉后的尾段 `onlyA` 与 `onlyB` 逐相对步计算 `DeltaTokens`、`DeltaCostUSD` 与行为分叉标记 `Diverged`；
  - 对两条分支末端最新的 `HeadTreeHash`，直接调用一次 `merkle.DiffTrees(store, hashA, hashB)`，跳过所有未修改目录子树，只产出真正发生分歧的代码文件行级 Unified Diff。

### Q20. 如果让你把这个项目发成一篇顶会系统论文（如 SOSP / OSDI / MLSys / ASPLOS），最核心的学术贡献（Thesis）和实验评估（Evaluation）怎么设计？
- **考察意图**：针对研究型岗位或 MSc/PhD 面试官的拔高题。
- **满分答法**：
  - **核心 Thesis**：提出「**Execution-and-Context Co-Versioning + Compiler-Guided Prefix Stabilization**」范式——把多轮自治 Agent 视为同时操控「外存状态（Merkle Workspace）」与「易失注意力内存（KV-Cache Context）」的程序，将传统编译器 IR 优化（Def-Use 活跃度分析、分代虚拟页换出）与 Delta Debugging 因果二分系统性地引入 Agent 运行时；
  - **科学实验设计（Evaluation）**：
    1. **Microbenchmarks**：Merkle CoW 100 步 $\times$ 500 文件快照延迟与增量压缩比；HTTP/SSE 透明代理 P50/P99 转发开销；
    2. **End-to-End KV & Cost Matrix**：在 4 种真实后端策略（Anthropic/OpenAI/Gemini/vLLM）$\times$ 4 级编译选项（O0–O3）下测量 KV Hit Rate、Token Reduction、USD Cost Savings 与 TTFT Speedup；
    3. **Debugging Efficiency**：Causal Bisect 探针收敛步数（对比线性扫描）与 Top-1 根因定位精度；
    4. **Ablation Study（消融实验）**：对比「滑动窗口」vs「Epoch-Quantized VirtualPageSwap」对 KV-Cache 命中率的影响，证明单纯减 Token 不等于省钱降延迟。

---

## 第三部分：可直接复制的中英文简历 STAR Bullet Points & 研究生申请 SOP 模板

> 注：以下标有实测指标的量化数字均与 `benchmarks/RESULTS.md` 真实实测数据 100% 同步（严禁编造）。

### 3.1 中文简历模板（AI Infra / Systems / 后端 / Agent 工程岗）

**ChronoDAG — AI Agent 确定性时空回放引擎、KV-Cache 剖析器与上下文编译器（独立核心作者 / 开源项目）**
- **架构与存储引擎（Go / Merkle CoW / .atrace）**：设计并实现零 CGO 纯 Go 执行有向无环图（Execution DAG）与双模 SHA-256 内容寻址存储，构建基于域分离与 $O(|\Delta| \cdot D)$ 子树剪枝的分层 Merkle 文件系统及自校验 `.atrace` 二进制时空胶囊协议；在 500 文件 $\times$ 100 步工作区基准测试中，快照 P50 延迟低至 **113.20 ms**，增量压缩比达 **79.81x**（节省 **98.75%** 存储体积）。
- **透明双协议代理与零 Token 确定性回放**：研发支持 OpenAI / Anthropic / Gemini 的零缓冲 HTTP/SSE 透明代理与 MCP JSON-RPC 2.0 拦截网关，支持 `RECORD / REPLAY / FORK` 三态状态机与零外部依赖 Python SDK（`@trace` + `ChronoSession`）；实测代理转发 P50 开销仅 **+0.704 ms**（P99 **+1.691 ms**），实现离线零 Token 反事实分叉复现。
- **KV-Cache 剖析器与 ContextCC 上下文编译器（-O0 ~ -O3）**：对标 SGLang RadixAttention / vLLM APC 实现 4 策略块对齐 Radix 前缀树、叶子优先 LRU 与幽灵驱逐取证引擎，并将对话历史提升为类型化 Context IR 与 Def-Use 依赖图，落地前缀提升、反向活跃度死读消除、失败循环折叠与分代水位线虚拟换页 4 大 Pass；实测在真实多步事故胶囊上将 KV-Cache 命中率提升至 **87.7%**、最高削减 **51.8%** 输入 Token、降低 **78.7%** 推理成本并实现最高 **3.78x** TTFT 加速。
- **两阶段因果二分与纯浏览器 WASM Studio**：结合 $O(\log_2 N)$ 时间轴二分搜索与泛型 Zeller `ddmin` 上下文消融引擎，以平均 **4.33 步探针**（相较线性扫描提速 **8.73x**）实现 **100.0%** Top-1 根因定位精度；将全套 Go 内核编译至 `GOOS=js GOARCH=wasm` 驱动 React 19 + TypeScript 零后端静态 IDE。

### 3.2 English Resume Bullet Points (Big-Tech SWE / ML Systems / AI Infra)

**ChronoDAG — Deterministic Time-Travel Debugger, Multiverse Engine & KV-Cache Context Compiler for AI Agents** *(Go, WebAssembly, React 19, TypeScript, Python)*
- **Merkle CoW Storage & `.atrace` Protocol**: Architected a zero-CGO Go execution DAG, SHA-256 content-addressed store, and POSIX-normalized hierarchical Merkle tree with $O(|\Delta|\cdot D)$ subtree-pruning unified diff; achieved **113.20 ms** P50 snapshot latency and **79.81x** incremental compression (**98.75%** storage reduction) across a 100-step $\times$ 500-file workspace benchmark.
- **Zero-Token Replay & Dual-Protocol Proxy**: Built a zero-buffering HTTP/SSE transparent proxy (OpenAI/Anthropic/Gemini), MCP JSON-RPC 2.0 interceptor, and zero-dependency Python SDK (`ChronoSession`, `@trace`), adding only **+0.704 ms** P50 (**+1.691 ms** P99) forwarding overhead while enabling offline zero-token deterministic replay and counterfactual timeline branching.
- **Radix KV-Cache Simulator & `ContextCC` Compiler (`-O0`–`-O3`)**: Engineered a 4-backend (`anthropic`, `openai`, `gemini`, `vllm`) block-aligned Radix Prefix Tree with leaf-first LRU and ghost-node eviction forensics, coupled with a Def-Use `Context IR` optimizing compiler (`CanonicalPrefixHoist`, `DeadReadElimination`, `FailedLoopFolding`, epoch-quantized `VirtualPageSwap`); improved KV hit rates up to **87.7%**, reduced prompt tokens by up to **51.8%**, cut inference cost by up to **78.7%**, and delivered up to **3.78x** TTFT speedup.
- **Two-Phase Causal Bisect & Zero-Backend WASM Studio**: Implemented $O(\log_2 N)$ temporal binary search paired with generic Zeller `ddmin` context delta debugging (**100.0%** Top-1 localization accuracy in **4.33** probes) and compiled the identical Go core to `chronodag.wasm` powering an interactive, local-first React 19 debugger deployed on GitHub Pages.

### 3.3 研究生申请 Statement of Purpose (SOP) 技术亮点段落模板（CS / ML Systems / AI Systems）

> **English Paragraph (Ready for MSc / PhD SOP — Systems & ML Systems Track):**
>
> My systems research centers on closing the growing abstraction gap between modern LLM inference infrastructure and long-horizon autonomous agent runtimes. While building **ChronoDAG**, an open-source time-travel debugger and optimizing context compiler for AI agents, I observed that multi-turn agent trajectories fail for two deeply coupled systems reasons: unversioned workspace side effects make failures irreproducible, and subtle prefix perturbations—such as dynamic system timestamps or non-deterministic MCP tool ordering—silently trigger catastrophic KV-cache invalidation across inference backends. To address both problems from first principles, I designed a pure-Go execution multiverse engine unifying SHA-256 Merkle copy-on-write filesystem snapshots, a block-aligned Radix Prefix Tree simulator with leaf-first LRU ghost-eviction forensics across four provider caching policies (`anthropic`, `openai`, `gemini`, and `vllm`), and `ContextCC`, an intermediate-representation compiler performing backward-liveness dead-read elimination and epoch-quantized virtual context paging. Across empirical benchmarks on multi-step engineering incident traces, `ContextCC` elevated KV-cache hit rates up to **87.7%**, reduced prompt token overhead by up to **51.8%**, and cut estimated inference costs by up to **78.7%**, while our two-phase temporal bisect and Zeller `ddmin` engine isolated root-cause context poison blocks in $O(\log_2 N)$ probes. Compiling the same zero-CGO Go core to WebAssembly enabled an interactive, zero-backend browser studio where sensitive traces never leave local memory. This project crystallized my conviction that next-generation agent frameworks must be co-designed as compilers and operating systems for stateful reasoning—a research direction I am eager to pursue at [Target University].

---

## 第四部分：全球开源首发热推发帖文案包（HN / Reddit / X / V2EX）

### 4.1 Hacker News — `Show HN` 首发文案

- **Title (严格控制 80 字符内，克制硬核不吹牛)**：
  `Show HN: ChronoDAG – Time-travel debugger and KV-cache compiler for AI agents`
- **URL**：指向你的 GitHub Pages Live Studio 或 GitHub 仓库首页
- **Author's First Comment（HN 最看重坦诚的技术权衡与可复现细节）**：
  > Hi HN! I built ChronoDAG because debugging 30-step coding/MCP agents was driving me crazy for two reasons:
  >
  > 1. Re-running an agent to reproduce a failure at step 25 burns tokens, drifts non-deterministically, and mutates the local repo without giving you a clean rollback point.
  > 2. Subtle bugs like a dynamic timestamp in a system prompt or shuffled MCP tool schemas silently bust KV-cache prefixes—multiplying cost and TTFT without throwing a single error.
  >
  > ChronoDAG is a pure-Go engine compiled to both a native CLI and a zero-backend WebAssembly module (so the web studio runs 100% client-side on GitHub Pages; `.atrace` capsules never leave your browser).
  >
  > What it actually does:
  > - **Merkle CoW + `.atrace` capsules**: Captures LLM HTTP/SSE traffic, MCP JSON-RPC calls, and POSIX-normalized Merkle filesystem snapshots into a single SHA-256-verified binary archive. In our 100-step x 500-file benchmark, P50 snapshot latency is 113.20 ms with 79.81x incremental compression.
  > - **Zero-token replay & counterfactual fork**: Replay steps 1..k deterministically at $0 cost, roll back the workspace via Merkle materialize, inject a `prompt_edit` or `tool_override`, and diff the two universes side by side.
  > - **KV-Cache X-Ray + `ContextCC` (`-O0`..`-O3`)**: Simulates block-aligned Radix prefix caching across `anthropic`, `openai`, `gemini`, and `vllm` (with leaf-first LRU + ghost nodes to separate HBM `CACHE_EVICTION` from prefix mutations), then lifts prompts into a Def-Use Context IR to run prefix hoisting, dead-read elimination, failed-loop folding, and epoch-quantized virtual paging (avoiding the sliding-window KV-thrashing trap). On our real incident traces, `-O3` cuts costs by up to 78.7% and boosts TTFT by up to 3.78x.
  > - **Two-phase Causal Bisect**: $O(\log_2 N)$ temporal binary search + Zeller's `ddmin` delta debugging over context blocks to pinpoint the minimal poison block.
  >
  > Happy to answer questions about the Radix LRU eviction model, the `.atrace` wire format, or Go->WASM trade-offs!

### 4.2 Reddit — `r/LocalLLaMA` 深度技术帖

- **Title**：
  `I built a pure-Go + WASM KV-Cache X-Ray, Context Compiler (-O0..-O3), and Time-Travel Debugger for coding/MCP agents (models vLLM PagedAttention LRU eviction, Anthropic, OpenAI & Gemini)`
- **Body**：
  > If you run long-horizon coding agents locally on **vLLM** (or against Claude/OpenAI/Gemini), you've probably noticed two brutal failure modes:
  > 1. One dynamic timestamp or reordered MCP tool schema wipes out your entire prefix cache.
  > 2. Naive "sliding window" context truncation actually **destroys** prefix caching on every turn because popping old messages from the head shifts every downstream token block.
  >
  > I built **ChronoDAG** (Apache-2.0, Go + WASM + zero-dep Python SDK) to inspect and fix this scientifically:
  > - **4-Backend Radix KV Simulator**: Models `vllm` (16-token blocks, finite HBM block pool with leaf-first LRU + ghost-node `CACHE_EVICTION` detection), `anthropic` (128-tok / 1024 min / 90% read discount / +25% write surcharge), `openai`, and `gemini`.
  > - **Godbolt-style `ContextCC` Compiler**: Click `-O0` -> `-O1` -> `-O2` -> `-O3` live in the browser WASM studio to see the exact IR Def-Use graph, dead `read_file` tombstones, failed retry-loop folding, and **epoch-quantized** virtual page swapping (quantizing eviction boundaries in 4-turn epochs so KV prefixes stay warm!).
  > - **Empirical Results** (100% measured, reproducible via `python benchmarks/run_benchmarks.py`):
  >   - Proxy forwarding overhead: **+0.704 ms** P50 / **+1.691 ms** P99
  >   - ContextCC cost savings: up to **78.7%** | Token reduction: up to **51.8%** | TTFT speedup: up to **3.78x**
  >   - Causal Bisect: isolates root-cause step in **4.33** probes vs linear scan.
  >
  > Live zero-backend WASM playground & repo link in comments. Would love feedback from folks running vLLM/SGLang APC in production!

### 4.3 Reddit — `r/MachineLearning` (`[P]` Project Tag)

- **Title**：
  `[P] ChronoDAG: Deterministic Multiverse Execution DAG, Compiler-Guided KV-Cache Stabilization (ContextCC), and Zeller ddmin Causal Bisect for Autonomous Agents`
- **Body**：聚焦形式化问题定义（Execution-and-Context Co-Versioning）、`Context IR` Def-Use 活跃度分析、Epoch-Quantized Virtual Paging 相对传统滑动窗口的 Prefix-Stability 优势、以及两阶段 Temporal Binary Search + `ddmin` + CRS 的定位评测，附 `docs/ARCHITECTURE.md` 白皮书与 `benchmarks/RESULTS.md` 复现链接。

### 4.4 X / Twitter 病毒式 6 连推（Launch Thread）

- **Tweet 1 (Hook + Hero Banner / Studio 动图)**：
  > Debugging a 30-step AI agent today feels like debugging C++ in 1995 with `printf`—except every `printf` costs $0.40 and mutates your disk.
  >
  > Meet **ChronoDAG** (open-source, Apache-2.0):
  > **Git + Perfetto + Godbolt Compiler Explorer for AI Agents.**
  >
  > Pure Go + Zero-Backend WebAssembly. Try it in your browser right now (no API key needed) 🧵👇
- **Tweet 2 (KV-Cache Avalanche Pain)**：
  > Why did your coding agent bill spike 6x?
  > One ISO timestamp in your system prompt or 2 shuffled MCP tools silently invalidated 18,000 tokens of KV-Cache.
  > ChronoDAG's **KV-Cache X-Ray** pinpoints the exact diverging byte offset across `anthropic`, `openai`, `gemini`, and `vllm` PagedAttention.
- **Tweet 3 (Godbolt for Prompts: ContextCC)**：
  > We built **ContextCC** — a real IR compiler for LLM context (`-O0` to `-O3`):
  > • `-O1` CanonicalPrefixHoist (lossless! freezes prefix bytes)
  > • `-O2` Backward-liveness DeadReadElimination + FailedLoopFolding
  > • `-O3` Epoch-Quantized VirtualPageSwap (unlike sliding windows, it preserves KV-cache prefix hits!)
  > Measured: up to **78.7%** cost cut & **3.78x** TTFT speedup.
- **Tweet 4 (Zero-Token Multiverse Fork + Merkle CoW)**：
  > Every agent step gets a SHA-256 Merkle CoW workspace snapshot (113.20 ms P50, 79.81x compression) packed into a single `.atrace` time-capsule.
  > Rewind to Step 18, fork a parallel universe with a `prompt_edit` or MCP `tool_override` at **0 replay tokens**, and diff the two codebases side by side.
- **Tweet 5 (Causal Bisect)**：
  > Stop reading 40k-token logs linearly.
  > ChronoDAG runs $O(\log_2 N)$ Temporal Binary Search + Zeller's `ddmin` Context Delta Debugging to isolate the exact culprit step and minimal poison context block in **4.33 probes**.
- **Tweet 6 (CTA)**：
  > 100% Pure Go core compiled to a single CLI + client-side `chronodag.wasm` + zero-dependency Python SDK (`@trace` / `ChronoSession`).
  >
  > Star & explore the live WASM Studio (3 real agent incidents preloaded):
  > 🔗 GitHub: `<repo-url>`
  > 🌐 Live Playground: `<pages-url>`

### 4.5 V2EX (`/go/create` 或 `/go/programmer`) 极客首发帖

- **标题**：`开源了一个硬核 AI Agent 调试器 ChronoDAG：Git 时光机 + KV-Cache 字节级剖析 + Godbolt 风格上下文编译器（纯 Go + 零后端 WASM）`
- **正文要点**：
  - 痛点共鸣：写 Coding Agent / MCP Agent 时，跑 30 步挂了重跑既烧钱又不可复现，日志里塞个时间戳或 MCP 工具乱序直接把 Anthropic / OpenAI / vLLM 的 KV-Cache 打穿；
  - 硬核卖点：纯 Go 零 CGO 实现，一套代码同时编译为原生 CLI + 浏览器 `chronodag.wasm`（拖本地 `.atrace` 进 GitHub Pages 零上传纯本地跑）；
  - 实测数据透明公开：Merkle CoW 500 文件 100 步快照 P50 仅 `113.20 ms`（压缩比 `79.81x`）、HTTP/SSE 透明代理 P50 开销 `+0.704 ms`、ContextCC `-O3` 最高省 `78.7%` 费用 & 最高 `3.78x` TTFT 加速、两阶段 `bisect` + `ddmin` 平均 `4.33` 步锁定根因；
  - 谦逊结尾：欢迎 V 友体验在线 WASM Studio（内置 3 个真实 Agent 工程事故胶囊），提 Issue / PR 拍砖！
