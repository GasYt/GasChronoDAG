// 顶部航天指挥栏：胶囊选择器 + 拖拽离线加载 .atrace + 4 大缓存策略切换器 + 实时 WASM KPI 卡片

import React, { useRef } from 'react';
import {
  Activity,
  Cpu,
  Database,
  GitBranch,
  Layers,
  Plug,
  Sparkles,
  Upload,
  Zap,
} from 'lucide-react';
import type {
  BackendPolicy,
  CapsuleSummary,
  ContextCompileResult,
  DAGTopology,
  KVCacheAnalysis,
  StudioViewId,
} from '../types/chronodag';
import { BUILTIN_CAPSULES } from '../bridge/wasmBridge';
import { formatTokens, formatUSD } from '../utils/dagUtils';

interface TopCommandBarProps {
  capsules: Record<string, CapsuleSummary>;
  activeCapsuleId: string;
  onSelectCapsule: (idOrBuiltinSlug: string) => void;
  onUploadFile: (file: File) => void;
  backend: BackendPolicy;
  onSelectBackend: (b: BackendPolicy) => void;
  activeView: StudioViewId;
  onSelectView: (v: StudioViewId) => void;
  dag: DAGTopology | null;
  activeBranch: string;
  kvAnalysis: KVCacheAnalysis | null;
  o3Preview: ContextCompileResult | null;
  wasmLatencyMs: number;
  wasmSizeKB: number;
  isLoading: boolean;
  onOpenPluginModal: () => void;
}

const BACKENDS: Array<{
  id: BackendPolicy;
  label: string;
  badge: string;
}> = [
  { id: 'anthropic', label: 'Anthropic', badge: 'BP-4 Block' },
  { id: 'openai', label: 'OpenAI', badge: '1024+ Auto' },
  { id: 'gemini', label: 'Gemini', badge: 'Implicit/TTL' },
  { id: 'deepseek', label: 'DeepSeek', badge: '64-Tok 90%' },
  { id: 'vllm', label: 'vLLM', badge: '16-Tok Radix' },
];

const VIEW_TABS: Array<{
  id: StudioViewId;
  label: string;
  sub: string;
}> = [
  { id: 'multiverse', label: '01 MULTIVERSE DAG', sub: 'Fork & Universe Diff' },
  { id: 'timetravel', label: '02 TIME-TRAVEL', sub: 'LLM • MCP • Merkle FS' },
  { id: 'kvxray', label: '03 KV X-RAY & COMPILER', sub: 'Waterfall & ContextCC' },
  { id: 'bisect', label: '04 CAUSAL BISECT', sub: 'ddmin & CRS Radar' },
];

export const TopCommandBar: React.FC<TopCommandBarProps> = ({
  capsules,
  activeCapsuleId,
  onSelectCapsule,
  onUploadFile,
  backend,
  onSelectBackend,
  activeView,
  onSelectView,
  dag,
  activeBranch,
  kvAnalysis,
  o3Preview,
  wasmLatencyMs,
  wasmSizeKB,
  isLoading,
  onOpenPluginModal,
}) => {
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const branchList = dag ? Object.values(dag.branches) : [];
  const passedCount = branchList.filter((b) => b.status === 'passed').length;
  const failedCount = branchList.filter((b) => b.status === 'failed').length;
  const totalNodes = dag ? Object.keys(dag.nodes).length : 0;

  const hitRate = kvAnalysis ? kvAnalysis.overallHitRate : 0;
  const hitColor =
    hitRate >= 70
      ? 'text-signal-emerald'
      : hitRate >= 40
        ? 'text-signal-amber'
        : 'text-signal-crimson';

  const savedUSD = o3Preview ? o3Preview.savedCostUSD : 0;
  const savingsPct = o3Preview ? o3Preview.savingsPct : 0;
  const savedTokens = o3Preview ? o3Preview.savedTokens : 0;

  // 合并内置 3 个真实工程事故与用户拖拽加载的自定义胶囊
  const builtinSlugs = new Set(BUILTIN_CAPSULES.map((b) => b.slug));
  const customCapsules = Object.values(capsules).filter(
    (c) => !builtinSlugs.has(c.id)
  );

  return (
    <header className="shrink-0 border-b border-space-700 bg-space-950/95 backdrop-blur-md">
      {/* 第一行：主控标识 + 胶囊切换/上传 + 4 大缓存策略切换 + WASM 引擎状态 */}
      <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-2.5 border-b border-space-800">
        {/* 品牌徽标 */}
        <div className="flex items-center gap-3">
          <div className="relative flex h-9 w-9 items-center justify-center rounded-lg border border-cyan-500/40 bg-cyan-950/40 shadow-glow-cyan">
            <GitBranch className="h-4 w-4 text-signal-cyan" />
            <span className="absolute -right-1 -top-1 h-2.5 w-2.5 rounded-full bg-signal-emerald ring-2 ring-space-950" />
          </div>
          <div>
            <div className="flex items-center gap-2">
              <span className="font-mono text-sm font-bold tracking-wider text-slate-100">
                CHRONODAG <span className="text-signal-cyan">STUDIO</span>
              </span>
              <span className="rounded border border-cyan-500/30 bg-cyan-500/10 px-1.5 py-0.5 font-mono text-[10px] font-semibold text-signal-cyan">
                WASM KERNEL
              </span>
            </div>
            <p className="font-mono text-[11px] text-slate-400">
              Deterministic Multiverse Debugger &amp; Context Compiler IDE
            </p>
          </div>
        </div>

        {/* 事故胶囊选择器 + 离线拖拽导入按钮 */}
        <div className="flex flex-wrap items-center gap-2">
          <div className="flex items-center gap-1.5 rounded-lg border border-space-700 bg-space-900 px-2.5 py-1.5">
            <Database className="h-3.5 w-3.5 text-signal-cyan" />
            <span className="font-mono text-[11px] uppercase tracking-wider text-slate-400">
              Capsule:
            </span>
            <select
              aria-label="Select Incident Capsule"
              value={activeCapsuleId}
              onChange={(e) => onSelectCapsule(e.target.value)}
              disabled={isLoading}
              className="bg-transparent font-mono text-xs font-semibold text-slate-100 focus:outline-none cursor-pointer pr-2"
            >
              <optgroup label="Built-in Production Incidents (.atrace)" className="bg-space-900">
                {BUILTIN_CAPSULES.map((b) => (
                  <option key={b.slug} value={b.slug} className="bg-space-900 text-slate-100">
                    {b.title} — {b.tag}
                  </option>
                ))}
              </optgroup>
              {customCapsules.length > 0 && (
                <optgroup label="Local Uploaded Capsules" className="bg-space-900">
                  {customCapsules.map((c) => (
                    <option key={c.id} value={c.id} className="bg-space-900 text-slate-100">
                      {c.name || c.id} ({c.nodeCount} nodes)
                    </option>
                  ))}
                </optgroup>
              )}
            </select>
          </div>

          <input
            ref={fileInputRef}
            type="file"
            accept=".atrace,application/octet-stream"
            className="hidden"
            onChange={(e) => {
              const f = e.target.files?.[0];
              if (f) {
                onUploadFile(f);
                e.target.value = '';
              }
            }}
          />
          <button
            type="button"
            onClick={() => fileInputRef.current?.click()}
            title="Drop any .atrace file anywhere or click to open offline"
            className="flex items-center gap-1.5 rounded-lg border border-space-600 bg-space-850 px-2.5 py-1.5 font-mono text-xs text-slate-200 transition hover:border-cyan-500/60 hover:bg-space-800 hover:text-signal-cyan"
          >
            <Upload className="h-3.5 w-3.5 text-signal-cyan" />
            <span>Load .atrace</span>
          </button>

          <button
            type="button"
            onClick={onOpenPluginModal}
            title="One-click plugin installer & MCP config for Antigravity, Codex, Claude Code, DeepSeek, Cursor, Windsurf, Hermes & SDKs"
            className="flex items-center gap-1.5 rounded-lg border border-emerald-400/60 bg-emerald-500/20 px-3 py-1.5 font-mono text-xs font-bold text-signal-emerald shadow-glow-emerald transition hover:bg-emerald-500/30"
          >
            <Plug className="h-3.5 w-3.5" />
            <span>Plug &amp; Deploy</span>
          </button>
        </div>

        {/* 后端 KV-Cache 策略切换器 */}
        <div className="flex items-center gap-1 rounded-lg border border-space-700 bg-space-900 p-1">
          <span className="px-2 font-mono text-[10px] uppercase tracking-wider text-slate-400">
            KV Policy
          </span>
          {BACKENDS.map((b) => {
            const active = backend === b.id;
            return (
              <button
                key={b.id}
                type="button"
                onClick={() => onSelectBackend(b.id)}
                className={`flex items-center gap-1.5 rounded-md px-2.5 py-1 font-mono text-xs transition ${
                  active
                    ? 'bg-cyan-500/20 text-signal-cyan border border-cyan-400/50 shadow-glow-cyan'
                    : 'text-slate-400 hover:bg-space-800 hover:text-slate-200 border border-transparent'
                }`}
              >
                <span className="font-semibold">{b.label}</span>
                <span className="hidden xl:inline text-[10px] opacity-75">
                  {b.badge}
                </span>
              </button>
            );
          })}
        </div>

        {/* WASM 实时探针指示灯 */}
        <div className="hidden 2xl:flex items-center gap-2 rounded-lg border border-emerald-500/25 bg-emerald-950/20 px-2.5 py-1 font-mono text-[11px] text-emerald-300 tabular-nums">
          <Cpu className="h-3.5 w-3.5 text-signal-emerald" />
          <span>
            Go/WASM {wasmSizeKB > 0 ? `${wasmSizeKB}KB` : 'READY'} •{' '}
            {wasmLatencyMs.toFixed(2)}ms
          </span>
        </div>
      </div>

      {/* 第二行：4 大核心视图导航切换器 + 4 张实时 KPI 卡片 */}
      <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-2">
        {/* 4 大工程视图 Tab */}
        <nav className="flex flex-wrap items-center gap-1.5" aria-label="Primary Studio Views">
          {VIEW_TABS.map((tab) => {
            const active = activeView === tab.id;
            return (
              <button
                key={tab.id}
                type="button"
                onClick={() => onSelectView(tab.id)}
                className={`group flex flex-col rounded-lg border px-3 py-1.5 text-left transition ${
                  active
                    ? 'border-cyan-400/60 bg-cyan-950/35 shadow-glow-cyan'
                    : 'border-space-750 bg-space-900/70 hover:border-space-600 hover:bg-space-850'
                }`}
              >
                <span
                  className={`font-mono text-xs font-bold tracking-wide ${
                    active ? 'text-signal-cyan' : 'text-slate-200 group-hover:text-white'
                  }`}
                >
                  {tab.label}
                </span>
                <span className="font-mono text-[10px] text-slate-400">
                  {tab.sub}
                </span>
              </button>
            );
          })}
        </nav>

        {/* 4 张实时 WASM 计算 KPI 卡片 */}
        <div className="grid grid-cols-2 sm:grid-cols-4 gap-2">
          {/* KPI 1: Branches */}
          <div className="flex items-center gap-2.5 rounded-lg border border-space-750 bg-space-900/90 px-3 py-1.5">
            <GitBranch className="h-4 w-4 shrink-0 text-signal-cyan" />
            <div className="font-mono tabular-nums">
              <div className="text-[10px] uppercase tracking-wider text-slate-400">
                Branches
              </div>
              <div className="flex items-baseline gap-1.5 text-xs font-bold text-slate-100">
                <span>{branchList.length}</span>
                <span className="text-[10px] font-normal text-signal-emerald">
                  {passedCount}P
                </span>
                <span className="text-[10px] font-normal text-signal-crimson">
                  {failedCount}F
                </span>
              </div>
            </div>
          </div>

          {/* KPI 2: Steps */}
          <div className="flex items-center gap-2.5 rounded-lg border border-space-750 bg-space-900/90 px-3 py-1.5">
            <Layers className="h-4 w-4 shrink-0 text-violet-400" />
            <div className="font-mono tabular-nums">
              <div className="text-[10px] uppercase tracking-wider text-slate-400">
                Steps ({activeBranch || 'main'})
              </div>
              <div className="flex items-baseline gap-1.5 text-xs font-bold text-slate-100">
                <span>{totalNodes}</span>
                <span className="text-[10px] font-normal text-slate-400">
                  DAG nodes
                </span>
              </div>
            </div>
          </div>

          {/* KPI 3: KV Hit Rate */}
          <div className="flex items-center gap-2.5 rounded-lg border border-space-750 bg-space-900/90 px-3 py-1.5">
            <Zap className="h-4 w-4 shrink-0 text-signal-amber" />
            <div className="font-mono tabular-nums">
              <div className="text-[10px] uppercase tracking-wider text-slate-400">
                KV Hit Rate
              </div>
              <div className={`flex items-baseline gap-1.5 text-xs font-bold ${hitColor}`}>
                <span>{hitRate.toFixed(1)}%</span>
                {kvAnalysis && kvAnalysis.bustCount > 0 && (
                  <span className="text-[10px] font-normal text-signal-crimson">
                    {kvAnalysis.bustCount} busts
                  </span>
                )}
              </div>
            </div>
          </div>

          {/* KPI 4: Potential Cost Savings */}
          <div className="flex items-center gap-2.5 rounded-lg border border-emerald-500/25 bg-emerald-950/15 px-3 py-1.5">
            <Sparkles className="h-4 w-4 shrink-0 text-signal-emerald" />
            <div className="font-mono tabular-nums">
              <div className="text-[10px] uppercase tracking-wider text-emerald-300/80">
                Potential Savings (-O3)
              </div>
              <div className="flex items-baseline gap-1.5 text-xs font-bold text-signal-emerald">
                <span>-{savingsPct.toFixed(1)}%</span>
                <span className="text-[10px] font-normal text-slate-300">
                  ({formatUSD(savedUSD)} • {formatTokens(savedTokens)} tok)
                </span>
              </div>
            </div>
          </div>
        </div>
      </div>

      {/* 顶部微加载进度扫描条 */}
      {isLoading && (
        <div className="h-0.5 w-full overflow-hidden bg-space-900">
          <div className="h-full w-1/3 animate-pulse bg-signal-cyan" />
        </div>
      )}
      {!isLoading && (
        <div className="hidden">
          <Activity />
        </div>
      )}
    </header>
  );
};
