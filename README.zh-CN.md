<div align="center">

<img src="./docs/assets/hero-banner.svg" alt="ChronoDAG Hero Banner" width="100%" />

<br/>

[![CI](https://img.shields.io/github/actions/workflow/status/gaoyitao403-hub/GasChronoDAG/ci.yml?branch=main&label=CI&style=flat-square&logo=githubactions&logoColor=white)](https://github.com/gaoyitao403-hub/GasChronoDAG/actions/workflows/ci.yml)
[![Live Studio](https://img.shields.io/badge/在线_Studio-零后端_WASM-22D3EE?style=flat-square&logo=webassembly&logoColor=white)](https://gaoyitao403-hub.github.io/GasChronoDAG/)
[![Go Engine](https://img.shields.io/badge/Go-1.26_纯标准库内核-00ADD8?style=flat-square&logo=go&logoColor=white)](./core/go.mod)
[![JS/TS SDK](https://img.shields.io/badge/JS%2FTS_SDK-%40chronodag%2Fsdk-F59E0B?style=flat-square&logo=typescript&logoColor=white)](./sdk/js/package.json)
[![Python SDK](https://img.shields.io/badge/Python_SDK-零外部强制依赖-34D399?style=flat-square&logo=python&logoColor=white)](./sdk/python/pyproject.toml)
[![MCP](https://img.shields.io/badge/MCP_Server-8_大原生工具-A855F7?style=flat-square)](./docs/INTEGRATIONS.md)
[![License](https://img.shields.io/badge/License-Apache_2.0-64748B?style=flat-square)](./LICENSE)

[English](./README.md) | **简体中文**

### **面向自治 AI 与 MCP Agent 的「Git + Perfetto + Godbolt 编译器浏览器」**

*将多轮大模型推理、MCP 工具调用与工作区 Merkle CoW 快照封装进自校验 `.atrace` 时空胶囊；支持 **零 Token 离线确定性回放** 与 **平行宇宙反事实分叉**；内建覆盖 `anthropic` / `openai` / `gemini` / `deepseek` / `vllm` 五大策略的字节级 **KV-Cache X-Ray**、`ContextCC (-O0..-O3)` 上下文优化编译器、$O(\log_2 N)$ 两阶段 **Causal Bisect + `ddmin`**，并提供一键直装 **Antigravity / Claude Code / Codex / DeepSeek / Cursor / Windsurf / Cline / Hermes** 与零依赖 JS/TS & Python SDK。*

</div>

---

## 为什么需要 ChronoDAG？

传统的 JSONL Trace 日志面板（Span Viewer）在调试长链路 Coding / MCP Agent 时存在四大结构性盲区：

1. **磁盘副作用不可复现**：32 步 Agent 在第 29 步挂掉单测时，重跑不仅消耗昂贵 Token、因采样抖动走出完全不同的分支，还会反复污染本地代码库且没有干净回滚点。
2. **隐形 KV-Cache 缓存雪崩**：System Prompt 里一个动态 ISO 时间戳，或两个乱序注册的 MCP 工具 Schema，就能瞬间击穿数万 Token 前缀缓存——推理费用飙升 $3\times$–$10\times$、TTFT 暴涨，却不报任何 HTTP 错误。
3. **朴素滑动窗口反效果陷阱**：普通框架逐轮弹掉最老消息，导致每轮前缀 Token 偏移左移、**KV-Cache 命中率直接跌为 0%**，越裁越贵。
4. **线性 $O(N)$ 人工排障地狱**：工程师被迫肉眼翻阅 40K+ Token 历史，难以区分真正的「首错步 / 毒上下文块」与下游级联报错噪音。

**ChronoDAG** 以**一套零 CGO 纯 Go 内核**同时编译为**原生单文件 CLI** 与 **浏览器零后端 WebAssembly (`chronodag.wasm`)**，从第一性原理彻底解决上述四大痛点。

---

## 系统架构全景

```mermaid
flowchart LR
    subgraph Runtime["Agent 与 MCP 运行时（零侵入）"]
        Agent["任意 Python / TS / Go Agent"]
        WS["本地代码工作区"]
    end

    subgraph Intercept["双协议透明拦截层"]
        HTTP["HTTP/1.1 + SSE 代理 (OpenAI / Anthropic / Gemini)"]
        MCP["MCP JSON-RPC 2.0 拦截网关"]
    end

    subgraph Core["纯 Go 核心引擎（原生 CLI + 浏览器 WASM 同源）"]
        Merkle["SHA-256 CAS + 分层 Merkle CoW"]
        DAG["平行宇宙执行 DAG 与 Fork 引擎"]
        Radix["四策略块对齐 Radix KV-Cache 仿真器"]
        CCC["ContextCC IR 上下文编译器 (-O0..-O3)"]
        Bisect["两阶段因果二分 + Zeller ddmin"]
    end

    Atrace[(".atrace 自校验时空胶囊 (CDAG\\x01)")]
    Studio["ChronoDAG Studio (React 19 + 静态 WASM IDE)"]

    Agent -->|"OPENAI_BASE_URL / ANTHROPIC_BASE_URL"| HTTP
    Agent -->|"JSON-RPC 2.0"| MCP
    WS <-->|"快照 / 原子回滚"| Merkle
    HTTP --> DAG
    MCP --> DAG
    Merkle --> Atrace
    DAG --> Atrace
    Atrace --> Radix
    Radix <--> CCC
    Atrace --> Bisect
    Atrace ==>|"纯本地拖拽零上传"| Studio
```

---

## Deploy Anywhere：全宿主通用插件与多语言 SDK 矩阵

ChronoDAG v0.2.0 内置 **8 工具原生 MCP stdio 服务器（`chronodag mcp-serve`）**、**跨宿主幂等自动安装器（`chronodag install <host>`）**、开箱即用插件包（[`plugins/`](./plugins/)），以及零外部依赖的 **JS/TS (`@chronodag/sdk`)** 与 **Python (`chronodag`)** SDK。

```bash
# 一行命令接入任意 AI Agent 宿主（写前自动生成 .bak 备份，支持 uninstall 干净回滚）
chronodag install antigravity     # Google Antigravity 完整插件包（chronodag_mcp + Skill + Rules + Logo）
chronodag install claude-code     # Claude Code MCP 幂等合并 + `chronodag wrap -host claude`
chronodag install codex           # OpenAI Codex CLI（~/.codex/config.toml [mcp_servers.chronodag]）
chronodag install cursor          # Cursor / Windsurf / Cline / Claude Desktop JSON 合并
chronodag install deepseek        # DeepSeek 64-tok 90% 折扣缓存透明代理与环境变量
chronodag install all --dry-run   # 零写入预览全部 10 大宿主部署方案
```

| 宿主 / 生态 | 安装或接入命令 | 原生能力 |
| :--- | :--- | :--- |
| **Google Antigravity** | `chronodag install antigravity` | 规范 6 文件插件包（`plugins/antigravity/`，`chronodag_mcp` 8 工具 + Skill + Rules） |
| **Claude Code / Desktop** | `chronodag install claude-code` / `claude-desktop` | 幂等 MCP JSON 合并 + `chronodag wrap -host claude` |
| **OpenAI Codex CLI** | `chronodag install codex` | 保留注释 TOML 合并 `[mcp_servers.chronodag]` + `chronodag wrap -host codex` |
| **DeepSeek (`chat`/`reasoner`)** | `chronodag wrap -host deepseek -- <cmd>` | `DEEPSEEK_BASE_URL` 透明代理 + 64-tok 90% 折扣策略（`-O1` 命中率 `3.2% -> 86.7%`，省费 `77.2%`） |
| **Cursor / Windsurf / Cline / Hermes** | `chronodag install cursor\|windsurf\|cline\|hermes` | 通用 MCP JSON / TOML / Proxy 模板（`plugins/universal-mcp/`） |
| **Universal JS/TS SDK** | [`sdk/js/`](./sdk/js/)（`@chronodag/sdk`，0 依赖） | `ChronoDAGClient`、`createFetchInterceptor()`、`ChronoDAGProxySession`、`ChronoDAGMCPClient`、`ChronoDAGWasm` |
| **Python SDK** | [`sdk/python/`](./sdk/python/)（`chronodag`，0 依赖） | `ChronoSession`、`@trace`、`DeepSeekAdapter`、`ChronoDAGPlugin`（`install` / `mcp_call`） |
| **在线 WASM Studio** | [`gaoyitao403-hub.github.io/GasChronoDAG`](https://gaoyitao403-hub.github.io/GasChronoDAG/) | 纯本地 `chronodag.wasm` + 顶部 `Plug & Deploy` 一键部署弹窗 |

完整多宿主配置路径、8 大 MCP 工具 Schema 与多语言调用范例请参阅 [`docs/INTEGRATIONS.md`](./docs/INTEGRATIONS.md)。

---

## 零后端浏览器 WebAssembly Studio

ChronoDAG Studio (`web/`) 将完全同源的 Go 核心引擎编译为 `chronodag.wasm` 直接运行在浏览器沙箱中：**无需后端服务器、无需 API Key、私有 `.atrace` 代码与 Prompt 永不离开本机内存**。

开箱内置 **3 个真实多步工程事故胶囊**：
- `auth-jwt-regression.atrace`：32 步 JWT 鉴权修复回归事故，含 2 条平行修复宇宙与第 19 步陈旧配置致错。
- `kv-cache-avalanche.atrace`：28 步 Multi-MCP 代理，System Prompt 动态时间戳与 MCP 工具乱序引发 KV 命中率暴跌。
- `infinite-test-loop.atrace`：24 步修测试死循环，充斥大量被后续覆盖的重复 `read_file` 与冗长报错重试栈。

**四大航天级诊断视图：**
1. **Multiverse DAG Graph（平行宇宙拓扑图）**：可视化多分支执行轨道，支持任意节点一键分叉（`prompt_edit` / `tool_override` / `context_compile`）与双宇宙指标 + 代码 Diff 并排对比。
2. **Time-Travel Inspector（时空滑块回放器）**：高精度时间轴联动展示 LLM Prompt/Response、MCP JSON-RPC 载荷、WASM 实时计算的 Merkle 磁盘树与行级 Unified Diff。
3. **KV-Cache X-Ray & Godbolt `ContextCC` 视图**：4 大后端策略实时切换、字节级击穿显微镜，以及交互式 `-O0 -> -O1 -> -O2 -> -O3` Context IR 依赖图与 Pass 折叠对比。
4. **Causal Bisect Lab（因果二分实验室）**：$O(\log_2 N)$ 二分搜索收敛轨迹、`ddmin` 最小致毒上下文块高亮与全局 CRS 责任排名。

---

## 30 秒快速上手

### 1. 一键全栈构建（CLI + WASM + 胶囊 + Web + 测试）

```powershell
# Windows (PowerShell 5.1+)
powershell -ExecutionPolicy Bypass -File .\scripts\build.ps1
```

```bash
# Linux / macOS
(cd core && go build -o ../bin/chronodag ./cmd/chronodag)
./bin/chronodag demo
```

### 2. CLI 核心诊断命令

```bash
# 字节级剖析 KV-Cache 击穿根因（支持 anthropic / openai / gemini / vllm）
./bin/chronodag xray -backend anthropic core/examples/fixtures/kv-cache-avalanche.atrace

# 运行 ContextCC 上下文编译优化（-O1 无损前缀冻结 / -O2 死读与死循环折叠 / -O3 分代虚拟换页）
./bin/chronodag compile -O3 -backend anthropic core/examples/fixtures/infinite-test-loop.atrace

# O(log2 N) 时间二分 + Zeller ddmin 上下文消融定位根因
./bin/chronodag bisect core/examples/fixtures/auth-jwt-regression.atrace

# 启动零 Token 离线确定性回放代理
./bin/chronodag replay -listen 127.0.0.1:18080 core/examples/fixtures/auth-jwt-regression.atrace
```

### 3. 零外部依赖 Python SDK（`sdk/python/`）

```python
from chronodag import ChronoSession, trace

@trace(name="inspect_jwt_config", kind="tool_call")
def inspect_config(path: str) -> dict:
    return {"path": path, "clock_skew_sec": 30}

# 1. 透明代理录制并导出自校验 .atrace 胶囊
with ChronoSession("incident.atrace", mode="record", upstream_url="https://api.openai.com") as sess:
    resp = sess.client().openai_chat(
        model="gpt-4o",
        messages=[{"role": "user", "content": "Diagnose JWT clock skew regression."}],
    )
    inspect_config("config/jwt.yaml")

# 2. 零 Token 离线确定性回放（完全断网可用）
with ChronoSession("incident.atrace", mode="replay") as replay_sess:
    same_resp = replay_sess.client().openai_chat(
        model="gpt-4o",
        messages=[{"role": "user", "content": "Diagnose JWT clock skew regression."}],
    )

# 3. 直接在 Python 中调用 KV-Cache X-Ray 与 ContextCC -O2
print(replay_sess.xray(backend="anthropic"))
print(replay_sess.compile(opt_level="O2", backend="anthropic"))
```

---

## 科学实测 Benchmark 数据

> **100% 真实实测、零编造**：以下全部指标均由 [`benchmarks/run_benchmarks.py`](./benchmarks/run_benchmarks.py) 直接调用编译产出的原生 `chronodag` 二进制实测生成。完整 48 组策略矩阵与测试环境详情见 [`benchmarks/RESULTS.md`](./benchmarks/RESULTS.md)。

<!-- BENCHMARK_SUMMARY_START -->
#### (a) Merkle CoW 增量存储与 (b) 透明代理转发开销

| 评测维度 | 负载规模 / 协议传输 | 实测结果 |
| :--- | :--- | :--- |
| **Merkle CoW 增量压缩比** | 100 步 × 500 个 Go 源文件（原始全量复制 `51.96 MB`） | **`.atrace` 仅 `666.73 KB`（`79.81x` 压缩 · 节省 `98.75%` 体积）** |
| **Merkle 快照与剪枝 Diff 延迟** | 500 文件磁盘扫描 / 第 1->100 步 Diff（297 变更文件） | **快照 P50 `113.20 ms`**（P99 `159.15 ms`）· **Diff P50 `45.37 ms`** |
| **HTTP JSON `RECORD` 代理开销** | 120 次请求对比直连（直连 P50 `0.951 ms`） | **P50 `1.655 ms`（净增仅 `+0.704 ms`）** · **P99 `+1.691 ms`** |
| **Streaming SSE `RECORD` 代理开销** | 120 次流式 SSE 对比直连（直连 P50 `0.967 ms`） | **P50 `1.688 ms`（净增仅 `+0.721 ms`）** · **P99 `+1.068 ms`** |
| **零 Token `REPLAY` 本地回放延迟** | 120 次断网离线确定性回放 | **P50 `1.306 ms`** · **P99 `15.854 ms`** · **`0` 上游调用 / `$0.00`** |

#### (c) `ContextCC` 四策略 × 四级编译核心收益（48 组真实实测精选）

| 事故胶囊 | 后端策略 | 优化对比 | KV 命中率 | Token 缩减率 | 美元成本节省 | TTFT 加速比 |
| :--- | :---: | :---: | ---: | ---: | ---: | ---: |
| `kv-cache-avalanche.atrace` | `anthropic` | `-O0 -> -O1` | `0.0% -> 85.3%` | `0.0%` *（100% 无损）* | **`-78.7%`** | **`2.50x`** |
| `kv-cache-avalanche.atrace` | `vllm` | `-O0 -> -O1` | `4.0% -> 87.7%` | `0.0%` *（100% 无损）* | **`-77.9%`** | **`3.78x`** |
| `kv-cache-avalanche.atrace` | `gemini` | `-O0 -> -O1` | `0.0% -> 83.2%` | `0.0%` *（100% 无损）* | **`-62.0%`** | **`2.16x`** |
| `kv-cache-avalanche.atrace` | `openai` | `-O0 -> -O3` | `0.0% -> 79.5%` | `-7.2%` | **`-44.1%`** | **`2.22x`** |
| `infinite-test-loop.atrace` | `vllm` | `-O0 -> -O2` | `75.4% -> 71.3%` | **`-50.8%`** | **`-45.2%`** | **`1.67x`** |
| `infinite-test-loop.atrace` | `openai` | `-O0 -> -O3` | `86.0% -> 68.3%` | **`-51.8%`** | **`-44.3%`** | **`1.09x`** |
| `auth-jwt-regression.atrace` | `anthropic` | `-O0 -> -O1` | `73.2% -> 81.4%` | `0.0%` *（100% 无损）* | **`-23.1%`** | **`1.17x`** |
| `auth-jwt-regression.atrace` | `openai` | `-O0 -> -O3` | `73.2% -> 66.8%` | **`-28.6%`** | **`-25.0%`** | **`1.10x`** |

#### (d) 两阶段 Causal Bisect 收敛步数与 Top-1 定位精度

| 轨迹胶囊 | 总步数 ($N$) | 二分探针数 | 相对线性加速 | 定位步骤 | Top-1 命中 | `ddmin` 毒块数 | Top-1 / Top-2 CRS |
| :--- | ---: | ---: | ---: | :---: | :---: | ---: | :---: |
| `auth-jwt-regression.atrace` | `32` | **`5`** | **`6.40x`** | `step 19` | **PASS** | `1` | `1.000 / 0.480` |
| `kv-cache-avalanche.atrace` | `28` | **`4`** | **`7.00x`** | `step 1` | **PASS** | `1` | `1.000 / 0.391` |
| `infinite-test-loop.atrace` | `24` | **`4`** | **`6.00x`** | `step 7` | **PASS** | `1` | `1.000 / 0.408` |
| `synthetic-scale-N64.atrace` | `64` | **`6`** | **`10.67x`** | `step 41` | **PASS** | `1` | `1.000 / 0.391` |
| `synthetic-scale-N128.atrace` | `128` | **`7`** | **`18.29x`** | `step 83` | **PASS** | `1` | `1.000 / 0.391` |

*Ground-Truth Top-1 定位精度：**100.0%**（4/4）· 平均相对线性扫描提速：**8.73x** · CLI 耗时：`20.3–26.5 ms`。*
<!-- BENCHMARK_SUMMARY_END -->

---

## 核心能力横向对比

| 能力维度 | **ChronoDAG** | LangSmith / Arize Phoenix | Promptfoo / 评测框架 | 裸 Git + 日志 | vLLM / SGLang APC |
| :--- | :---: | :---: | :---: | :---: | :---: |
| **每步 Merkle CoW 工作区快照** | **原生支持（零 `.git` 污染）** | 不支持 | 不支持 | 污染用户仓库 | 不支持 |
| **零 Token 离线确定性回放** | **支持（HTTP/SSE + MCP）** | 仅日志回看 | 需重调线上 API | 不支持 | 不支持 |
| **平行宇宙反事实分叉与 Diff** | **原生 DAG + 代码 Diff** | 不支持 | 静态矩阵 | 手动切分支 | 不支持 |
| **多后端字节级 KV-Cache 剖析** | **4 大策略 + 幽灵 LRU 取证** | 仅基础 Token 计数 | 不支持 | 不支持 | 仅推理时（无剖析） |
| **IR 上下文编译器（`-O0`..`-O3`）** | **Def-Use 活跃度 + 分代换页** | 不支持 | 不支持 | 不支持 | 不支持 |
| **$O(\log_2 N)$ 因果二分 + `ddmin`** | **内置两阶段 + CRS 排名** | 不支持 | 不支持 | 仅代码无上下文 | 不支持 |
| **零后端浏览器 WASM IDE** | **100% 纯前端本地 WASM** | 云端 / Docker DB | 本地 Node 服务 | 仅 CLI | GPU 集群 |

---

## 深度技术文档与源码宝典

- **全宿主插件、MCP 与多语言 SDK 集成指南**：[`docs/INTEGRATIONS.md`](./docs/INTEGRATIONS.md)
- **`.atrace` v1 协议规范（RFC 级）**：[`docs/SPEC_ATRACE.md`](./docs/SPEC_ATRACE.md)
- **系统架构白皮书（数据结构与复杂度证明）**：[`docs/ARCHITECTURE.md`](./docs/ARCHITECTURE.md)
- **科学基准测试报告（实测数据）**：[`benchmarks/RESULTS.md`](./benchmarks/RESULTS.md)
- **作者专属源码精讲、20 道大厂 AI Infra 面试深挖、简历/SOP 模板与开源宣发包**：[`docs/INTERVIEW_AND_APPLICATION_GUIDE.md`](./docs/INTERVIEW_AND_APPLICATION_GUIDE.md)
- **贡献指南**：[`CONTRIBUTING.md`](./CONTRIBUTING.md) · **开源协议**：[Apache-2.0](./LICENSE)
