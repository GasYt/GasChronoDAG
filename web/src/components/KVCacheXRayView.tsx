// 视图 3：KVCacheXRay & ContextCompilerView
// 上半部：KV-Cache Waterfall 瀑布图（绿=命中、红闪电=击穿）+ 字节级击穿显微镜（divergedByteOffset / rootCause / before vs after / 浪费金额与额外 TTFT）
// 下半部：Godbolt 风格双栏交互式 Context 编译器（O0/O1/O2/O3 实时 WASM 重算 + IR Def-Use 依赖图 + 各 Pass 折叠 Diff + 命中率/费用飙升对比卡片）

import React, { useEffect, useMemo, useState } from 'react';
import {
  ArrowRight,
  ChevronDown,
  ChevronRight,
  Cpu,
  Flame,
  Layers,
  Microscope,
  Network,
  ShieldCheck,
  Sparkles,
  TrendingUp,
  Zap,
} from 'lucide-react';
import type {
  BackendPolicy,
  ContextCompileResult,
  IRNode,
  KVBustEvent,
  KVCacheAnalysis,
  OptLevel,
} from '../types/chronodag';
import { formatTokens, formatUSD, shortHash } from '../utils/dagUtils';

interface KVCacheXRayViewProps {
  backend: BackendPolicy;
  activeBranch: string;
  kvAnalysis: KVCacheAnalysis | null;
  compileResult: ContextCompileResult | null;
  optLevel: OptLevel;
  isCompiling: boolean;
  onSelectOptLevel: (opt: OptLevel) => void;
  onJumpToNodeId?: (nodeId: string) => void;
}

const OPT_LEVELS: Array<{
  level: OptLevel;
  title: string;
  passes: string;
}> = [
  { level: 'O0', title: '-O0', passes: 'Raw Unoptimized Baseline' },
  { level: 'O1', title: '-O1', passes: 'CanonicalPrefixHoist' },
  { level: 'O2', title: '-O2', passes: '+ DeadReadElim & LoopFold' },
  { level: 'O3', title: '-O3', passes: '+ VirtualPageSwap (CAS)' },
];

function getRootCauseBadgeClass(cause: string): string {
  switch (cause) {
    case 'DYNAMIC_TIMESTAMP':
      return 'border-rose-500/50 bg-rose-500/20 text-rose-200';
    case 'TOOL_SCHEMA_REORDER':
      return 'border-amber-500/50 bg-amber-500/20 text-amber-200';
    case 'MID_HISTORY_EDIT':
      return 'border-violet-500/50 bg-violet-500/20 text-violet-200';
    case 'CACHE_EVICTION':
      return 'border-orange-500/50 bg-orange-500/20 text-orange-200';
    default:
      return 'border-cyan-500/50 bg-cyan-500/20 text-cyan-200';
  }
}

function getIRStatusMeta(status: string): {
  badge: string;
  stroke: string;
  fill: string;
} {
  const s = status.toLowerCase();
  if (s.includes('elim') || s.includes('dead') || s.includes('drop')) {
    return {
      badge: 'border-rose-500/40 bg-rose-950/40 text-rose-300 line-through',
      stroke: '#FF4D6A',
      fill: 'rgba(255, 77, 106, 0.14)',
    };
  }
  if (s.includes('hoist') || s.includes('canon')) {
    return {
      badge: 'border-emerald-500/40 bg-emerald-950/40 text-emerald-300',
      stroke: '#10B981',
      fill: 'rgba(16, 185, 129, 0.16)',
    };
  }
  if (s.includes('fold')) {
    return {
      badge: 'border-amber-500/40 bg-amber-950/40 text-amber-300',
      stroke: '#FFB020',
      fill: 'rgba(255, 176, 32, 0.16)',
    };
  }
  if (s.includes('swap') || s.includes('page')) {
    return {
      badge: 'border-violet-500/40 bg-violet-950/40 text-violet-300',
      stroke: '#A855F7',
      fill: 'rgba(168, 85, 247, 0.16)',
    };
  }
  return {
    badge: 'border-cyan-500/30 bg-cyan-950/25 text-cyan-200',
    stroke: '#00E5FF',
    fill: 'rgba(0, 229, 255, 0.12)',
  };
}

// 计算两段前缀字符串的首个分叉字符下标，用于字节级显微镜精准染色
function splitDivergence(before: string, after: string) {
  const minLen = Math.min(before.length, after.length);
  let idx = 0;
  while (idx < minLen && before[idx] === after[idx]) {
    idx++;
  }
  return {
    shared: before.slice(0, idx),
    beforeTail: before.slice(idx),
    afterTail: after.slice(idx),
    localSplitIdx: idx,
  };
}

// 提取一段字符串的十六进制字节标尺（最多 16 字节）
function toHexPreview(str: string): string {
  const bytes = new TextEncoder().encode(str.slice(0, 16));
  return Array.from(bytes)
    .map((b) => b.toString(16).padStart(2, '0').toUpperCase())
    .join(' ');
}

export const KVCacheXRayView: React.FC<KVCacheXRayViewProps> = ({
  backend,
  activeBranch,
  kvAnalysis,
  compileResult,
  optLevel,
  isCompiling,
  onSelectOptLevel,
  onJumpToNodeId,
}) => {
  const [selectedBustIdx, setSelectedBustIdx] = useState<number>(0);
  const [selectedStepNum, setSelectedStepNum] = useState<number | null>(null);
  const [leftCompilerTab, setLeftCompilerTab] = useState<'passes' | 'messages'>(
    'passes'
  );
  const [openPassIndices, setOpenPassIndices] = useState<Record<number, boolean>>({
    0: true,
    1: true,
  });
  const [selectedIRNodeId, setSelectedIRNodeId] = useState<string>('');

  const busts = kvAnalysis?.allBustEvents || [];

  useEffect(() => {
    setSelectedBustIdx(0);
    setSelectedStepNum(busts[0]?.step ?? kvAnalysis?.steps[0]?.step ?? null);
  }, [kvAnalysis?.capsuleId, kvAnalysis?.branch, kvAnalysis?.backend]);

  const activeBust: KVBustEvent | null =
    busts[selectedBustIdx] || busts[0] || null;

  const maxStepTokens = useMemo(() => {
    if (!kvAnalysis || kvAnalysis.steps.length === 0) return 1;
    return Math.max(1, ...kvAnalysis.steps.map((s) => s.totalTokens));
  }, [kvAnalysis]);

  const snippetDiff = useMemo(() => {
    if (!activeBust) return null;
    return splitDivergence(activeBust.beforeSnippet, activeBust.afterSnippet);
  }, [activeBust]);

  // 为右侧 IR 依赖图计算分层 SVG 坐标
  const irGraphLayout = useMemo(() => {
    const nodes = compileResult?.irNodes || [];
    const edges = compileResult?.irEdges || [];
    const COLS = 3;
    const CARD_W = 195;
    const CARD_H = 54;
    const GAP_X = 28;
    const GAP_Y = 24;
    const PAD_X = 20;
    const PAD_Y = 20;

    const posMap: Record<
      string,
      { node: IRNode; x: number; y: number; cx: number; cy: number }
    > = {};

    const positioned = nodes.map((node, idx) => {
      const col = idx % COLS;
      const row = Math.floor(idx / COLS);
      const x = PAD_X + col * (CARD_W + GAP_X);
      const y = PAD_Y + row * (CARD_H + GAP_Y);
      const item = {
        node,
        x,
        y,
        cx: x + CARD_W / 2,
        cy: y + CARD_H / 2,
      };
      posMap[node.id] = item;
      return item;
    });

    const rows = Math.max(1, Math.ceil(nodes.length / COLS));
    const width = PAD_X * 2 + COLS * CARD_W + (COLS - 1) * GAP_X;
    const height = PAD_Y * 2 + rows * CARD_H + (rows - 1) * GAP_Y;

    return {
      positioned,
      posMap,
      edges,
      width,
      height,
      cardW: CARD_W,
      cardH: CARD_H,
    };
  }, [compileResult]);

  const selectedIRNode = useMemo(() => {
    if (!compileResult) return null;
    return (
      compileResult.irNodes.find((n) => n.id === selectedIRNodeId) ||
      compileResult.irNodes[0] ||
      null
    );
  }, [compileResult, selectedIRNodeId]);

  return (
    <div className="flex h-full min-h-0 flex-col divide-y divide-space-700 overflow-y-auto lg:overflow-hidden font-mono">
      {/* ==================== 上半部：KV-Cache Waterfall 瀑布图 + 字节级击穿显微镜 ==================== */}
      <div className="grid min-h-[300px] lg:h-[47%] shrink-0 grid-cols-1 lg:grid-cols-12 divide-y lg:divide-y-0 lg:divide-x divide-space-800 overflow-hidden">
        {/* 左上（7 列）：KV-Cache Waterfall 瀑布图 */}
        <section className="lg:col-span-7 flex min-h-0 flex-col overflow-hidden bg-space-900/50">
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-space-800 bg-space-950/80 px-3.5 py-2">
            <div className="flex items-center gap-2">
              <Zap className="h-4 w-4 text-signal-emerald" />
              <span className="text-xs font-bold text-slate-100">
                KV-CACHE PREFIX WATERFALL ({backend.toUpperCase()} • {activeBranch})
              </span>
            </div>
            {kvAnalysis?.policy && (
              <div className="flex flex-wrap items-center gap-2 text-[10px] text-slate-400 tabular-nums">
                <span className="rounded border border-space-750 bg-space-900 px-1.5 py-0.5">
                  Block: {kvAnalysis.policy.blockSizeTokens} tok
                </span>
                <span className="rounded border border-space-750 bg-space-900 px-1.5 py-0.5">
                  MinPrefix: {kvAnalysis.policy.minPrefixTokens} tok
                </span>
                <span className="rounded border border-rose-500/30 bg-rose-950/30 px-1.5 py-0.5 text-rose-300">
                  Wasted: {formatUSD(kvAnalysis.totalWastedUSD)} (+
                  {Math.round(kvAnalysis.totalExtraTTFTMs)}ms TTFT)
                </span>
              </div>
            )}
          </div>

          <div className="flex-1 overflow-y-auto p-3 space-y-1.5">
            {!kvAnalysis || kvAnalysis.steps.length === 0 ? (
              <div className="py-10 text-center text-xs text-slate-500">
                No LLM inference steps available on this branch for KV-Cache profiling.
              </div>
            ) : (
              kvAnalysis.steps.map((st) => {
                const hasBust = st.bustEvents.length > 0;
                const hitWidthPct = Math.max(
                  0,
                  (st.hitTokens / maxStepTokens) * 100
                );
                const missWidthPct = Math.max(
                  0.8,
                  (st.missTokens / maxStepTokens) * 100
                );
                const isFocused = selectedStepNum === st.step;

                return (
                  <div
                    key={`${st.nodeId}-${st.step}`}
                    onClick={() => {
                      setSelectedStepNum(st.step);
                      const bustIdx = busts.findIndex(
                        (b) => b.nodeId === st.nodeId || b.step === st.step
                      );
                      if (bustIdx >= 0) setSelectedBustIdx(bustIdx);
                      if (st.nodeId && onJumpToNodeId) {
                        onJumpToNodeId(st.nodeId);
                      }
                    }}
                    className={`group flex cursor-pointer items-center gap-2.5 rounded-lg border px-2.5 py-1.5 text-xs transition ${
                      isFocused
                        ? 'border-cyan-400/60 bg-space-850'
                        : hasBust
                          ? 'border-rose-500/30 bg-rose-950/10 hover:border-rose-400/60'
                          : 'border-space-800 bg-space-950/60 hover:border-space-600'
                    }`}
                  >
                    {/* 步号与闪电标记 */}
                    <div className="flex w-20 shrink-0 items-center gap-1 tabular-nums">
                      <span className="font-bold text-slate-300">
                        S#{String(st.step).padStart(2, '0')}
                      </span>
                      {hasBust ? (
                        <span className="inline-flex items-center rounded bg-rose-500/25 px-1 py-0.2 text-[10px] font-bold text-signal-crimson">
                          ⚡BUST
                        </span>
                      ) : (
                        <span className="text-[10px] text-emerald-400/80">
                          HIT
                        </span>
                      )}
                    </div>

                    {/* 瀑布横向堆叠条：绿=缓存前缀命中，红/青=未命中重算 */}
                    <div className="relative flex h-5 flex-1 items-center overflow-hidden rounded bg-space-900 p-0.5">
                      {st.hitTokens > 0 && (
                        <div
                          style={{ width: `${hitWidthPct}%` }}
                          className="h-full rounded-l bg-gradient-to-r from-emerald-600 to-signal-emerald transition-all"
                          title={`Hit: ${st.hitTokens} tokens`}
                        />
                      )}
                      {st.missTokens > 0 && (
                        <div
                          style={{ width: `${missWidthPct}%` }}
                          className={`h-full transition-all ${
                            hasBust
                              ? 'bg-gradient-to-r from-rose-600 to-signal-crimson'
                              : 'bg-cyan-500/45'
                          } ${st.hitTokens === 0 ? 'rounded-l' : ''} rounded-r`}
                          title={`Miss: ${st.missTokens} tokens`}
                        />
                      )}
                    </div>

                    {/* 右侧命中率与 Token 读数 */}
                    <div className="flex w-40 shrink-0 items-center justify-end gap-2 text-[11px] tabular-nums">
                      <span
                        className={`font-bold ${
                          hasBust
                            ? 'text-signal-crimson'
                            : st.hitRate >= 65
                              ? 'text-signal-emerald'
                              : 'text-signal-amber'
                        }`}
                      >
                        {st.hitRate.toFixed(0)}%
                      </span>
                      <span className="text-slate-400">
                        {formatTokens(st.hitTokens)}/{formatTokens(st.totalTokens)}
                      </span>
                    </div>
                  </div>
                );
              })
            )}
          </div>
        </section>

        {/* 右上（5 列）：字节级击穿显微镜（Byte-Level Prefix Bust Microscope） */}
        <section className="lg:col-span-5 flex min-h-0 flex-col overflow-hidden bg-space-900/70">
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-space-800 bg-space-950/80 px-3.5 py-2">
            <div className="flex items-center gap-2">
              <Microscope className="h-4 w-4 text-signal-crimson" />
              <span className="text-xs font-bold text-slate-100">
                BYTE-LEVEL BUST MICROSCOPE
              </span>
            </div>
            <span className="rounded border border-rose-500/35 bg-rose-950/30 px-2 py-0.5 text-[10px] font-bold text-rose-200">
              {busts.length} Bust Events
            </span>
          </div>

          <div className="flex-1 overflow-y-auto p-3 space-y-2.5 text-xs">
            {busts.length > 0 && activeBust ? (
              <>
                {/* 击穿事件快速切换胶囊条 */}
                <div className="flex flex-wrap gap-1">
                  {busts.map((b, idx) => (
                    <button
                      key={`${b.nodeId}-${b.step}-${idx}`}
                      type="button"
                      onClick={() => {
                        setSelectedBustIdx(idx);
                        setSelectedStepNum(b.step);
                      }}
                      className={`rounded border px-2 py-0.5 text-[10px] font-bold transition ${
                        idx === selectedBustIdx
                          ? 'border-rose-400 bg-rose-500/25 text-white shadow-glow-crimson'
                          : 'border-space-750 bg-space-950 text-slate-400 hover:text-rose-200'
                      }`}
                    >
                      ⚡ Step #{b.step}
                    </button>
                  ))}
                </div>

                {/* 核心偏移坐标、根因与浪费代价指标 */}
                <div className="grid grid-cols-2 sm:grid-cols-4 gap-1.5 rounded-lg border border-rose-500/30 bg-space-950 p-2.5 text-[11px] tabular-nums">
                  <div>
                    <div className="text-[10px] text-slate-500">Byte Offset</div>
                    <div className="font-bold text-signal-crimson">
                      @{activeBust.divergedByteOffset}{' '}
                      <span className="text-[10px] text-slate-400">
                        (0x{activeBust.divergedByteOffset.toString(16).toUpperCase()})
                      </span>
                    </div>
                  </div>
                  <div>
                    <div className="text-[10px] text-slate-500">Token / Section</div>
                    <div className="font-bold text-signal-amber">
                      Tok #{activeBust.divergedTokenIndex} • {activeBust.culpritSection}
                    </div>
                  </div>
                  <div>
                    <div className="text-[10px] text-slate-500">Wasted Cost</div>
                    <div className="font-bold text-rose-300">
                      +{formatUSD(activeBust.wastedUSD)}
                    </div>
                  </div>
                  <div>
                    <div className="text-[10px] text-slate-500">Extra TTFT</div>
                    <div className="font-bold text-rose-300">
                      +{Math.round(activeBust.extraTTFTMs)} ms
                    </div>
                  </div>
                </div>

                {/* Root Cause 标签与物理解释 */}
                <div className="flex flex-wrap items-center gap-2">
                  <span
                    className={`rounded border px-2 py-0.5 text-[10px] font-bold ${getRootCauseBadgeClass(
                      activeBust.rootCause
                    )}`}
                  >
                    ROOT CAUSE: {activeBust.rootCause}
                  </span>
                  {activeBust.lostTokens > 0 && (
                    <span className="text-[11px] text-slate-400 tabular-nums">
                      Invalidated Prefix: {formatTokens(activeBust.lostTokens)} tokens
                    </span>
                  )}
                </div>

                {activeBust.explanation && (
                  <p className="text-[11px] leading-relaxed text-slate-300">
                    {activeBust.explanation}
                  </p>
                )}

                {/* Before vs After 字节分叉显微镜对比 */}
                {snippetDiff && (
                  <div className="space-y-2 rounded-lg border border-space-750 bg-[#070A0F] p-2.5 text-[11px]">
                    <div>
                      <div className="mb-1 flex items-center justify-between text-[10px] text-slate-400">
                        <span className="font-bold text-rose-300">
                          PREVIOUS CACHED PREFIX (t-1)
                        </span>
                        <span className="text-slate-500">
                          HEX: {toHexPreview(snippetDiff.beforeTail || activeBust.beforeSnippet)}
                        </span>
                      </div>
                      <div className="overflow-x-auto whitespace-pre-wrap break-all rounded bg-space-950 p-2 leading-relaxed">
                        <span className="text-slate-400">{snippetDiff.shared}</span>
                        <span className="rounded bg-rose-500/30 px-0.5 font-bold text-rose-200 underline decoration-rose-400">
                          {snippetDiff.beforeTail || activeBust.beforeSnippet}
                        </span>
                      </div>
                    </div>

                    <div>
                      <div className="mb-1 flex items-center justify-between text-[10px] text-slate-400">
                        <span className="font-bold text-amber-300">
                          MUTATED INCOMING PREFIX (Step #{activeBust.step})
                        </span>
                        <span className="text-slate-500">
                          HEX: {toHexPreview(snippetDiff.afterTail || activeBust.afterSnippet)}
                        </span>
                      </div>
                      <div className="overflow-x-auto whitespace-pre-wrap break-all rounded bg-space-950 p-2 leading-relaxed">
                        <span className="text-slate-400">{snippetDiff.shared}</span>
                        <span className="rounded bg-amber-500/30 px-0.5 font-bold text-amber-200 underline decoration-amber-400">
                          {snippetDiff.afterTail || activeBust.afterSnippet}
                        </span>
                      </div>
                    </div>
                  </div>
                )}
              </>
            ) : (
              <div className="flex h-full flex-col items-center justify-center gap-2 rounded-lg border border-emerald-500/25 bg-emerald-950/10 p-6 text-center">
                <ShieldCheck className="h-7 w-7 text-signal-emerald" />
                <div className="font-bold text-emerald-300">
                  Zero Prefix Busts Detected on {activeBranch}
                </div>
                <div className="text-[11px] text-slate-400">
                  Prefix hash continuity preserved across all turns under {backend} policy.
                </div>
              </div>
            )}
          </div>
        </section>
      </div>

      {/* ==================== 下半部：Godbolt 风格双栏交互式 Context 编译器 ==================== */}
      <div className="flex min-h-[360px] flex-1 flex-col overflow-hidden bg-space-950/80">
        {/* 编译器控制头栏：O0 / O1 / O2 / O3 实时 WASM 重算按钮 + 命中率/费用飙升对比卡片 */}
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-space-800 bg-space-900/90 px-4 py-2">
          <div className="flex flex-wrap items-center gap-2">
            <div className="flex items-center gap-1.5">
              <Cpu className="h-4 w-4 text-signal-cyan" />
              <span className="text-xs font-bold tracking-wide text-white">
                ContextCC COMPILER EXPLORER
              </span>
            </div>

            <div className="flex items-center gap-1 rounded-lg border border-space-700 bg-space-950 p-1">
              {OPT_LEVELS.map((o) => {
                const active = optLevel === o.level;
                return (
                  <button
                    key={o.level}
                    type="button"
                    onClick={() => onSelectOptLevel(o.level)}
                    title={o.passes}
                    className={`flex items-center gap-1.5 rounded-md px-2.5 py-1 text-xs font-bold transition ${
                      active
                        ? 'bg-emerald-500/20 text-signal-emerald border border-emerald-400/60 shadow-glow-emerald'
                        : 'text-slate-400 hover:bg-space-850 hover:text-slate-100 border border-transparent'
                    }`}
                  >
                    <span>{o.title}</span>
                    <span className="hidden xl:inline text-[10px] font-normal opacity-80">
                      {o.passes}
                    </span>
                  </button>
                );
              })}
            </div>

            {isCompiling && (
              <span className="animate-pulse text-[11px] text-signal-cyan">
                Recompiling IR in Go WASM...
              </span>
            )}
          </div>

          {/* 实时命中率飙升与费用缩减对比卡片组 */}
          {compileResult && (
            <div className="flex flex-wrap items-center gap-2 text-[11px] tabular-nums">
              <div className="flex items-center gap-1.5 rounded-lg border border-emerald-500/35 bg-emerald-950/20 px-2.5 py-1">
                <TrendingUp className="h-3.5 w-3.5 text-signal-emerald" />
                <span className="text-slate-400">Hit Rate:</span>
                <span className="text-slate-300">
                  {compileResult.beforeCacheHitRate.toFixed(1)}%
                </span>
                <ArrowRight className="h-3 w-3 text-signal-emerald" />
                <span className="font-bold text-signal-emerald">
                  {compileResult.afterCacheHitRate.toFixed(1)}%
                </span>
              </div>

              <div className="flex items-center gap-1.5 rounded-lg border border-cyan-500/35 bg-cyan-950/20 px-2.5 py-1">
                <Sparkles className="h-3.5 w-3.5 text-signal-cyan" />
                <span className="text-slate-400">Cost:</span>
                <span className="text-slate-300">
                  {formatUSD(compileResult.beforeCostUSD)}
                </span>
                <ArrowRight className="h-3 w-3 text-signal-cyan" />
                <span className="font-bold text-signal-cyan">
                  {formatUSD(compileResult.afterCostUSD)} (-
                  {compileResult.savingsPct.toFixed(1)}%)
                </span>
              </div>

              <div className="flex items-center gap-1.5 rounded-lg border border-amber-500/35 bg-amber-950/20 px-2.5 py-1">
                <Flame className="h-3.5 w-3.5 text-signal-amber" />
                <span className="text-slate-400">Tokens:</span>
                <span className="text-slate-300">
                  {formatTokens(compileResult.beforeTokens)} →{' '}
                  <strong className="text-amber-200">
                    {formatTokens(compileResult.afterTokens)}
                  </strong>{' '}
                  (-{compileResult.reductionPct.toFixed(1)}%)
                </span>
              </div>
            </div>
          )}
        </div>

        {/* Godbolt 双栏主体：左栏 各 Pass 折叠 Diff & 编译前后消息对比 | 右栏 IR Def-Use 节点依赖图 */}
        <div className="grid min-h-0 flex-1 grid-cols-1 lg:grid-cols-12 divide-y lg:divide-y-0 lg:divide-x divide-space-800 overflow-hidden">
          {/* 左下（6 列）：Pass 折叠转换 Diff + 编译输出检视器 */}
          <section className="lg:col-span-6 flex min-h-0 flex-col overflow-hidden bg-space-900/40">
            <div className="flex items-center justify-between border-b border-space-800 bg-space-950/60 px-3.5 py-1.5 text-xs">
              <div className="flex items-center gap-1.5">
                <button
                  type="button"
                  onClick={() => setLeftCompilerTab('passes')}
                  className={`rounded px-2.5 py-1 text-[11px] font-bold transition ${
                    leftCompilerTab === 'passes'
                      ? 'bg-cyan-500/20 text-signal-cyan'
                      : 'text-slate-400 hover:text-slate-200'
                  }`}
                >
                  Pass Transformations ({compileResult?.diffs.length ?? 0})
                </button>
                <button
                  type="button"
                  onClick={() => setLeftCompilerTab('messages')}
                  className={`rounded px-2.5 py-1 text-[11px] font-bold transition ${
                    leftCompilerTab === 'messages'
                      ? 'bg-cyan-500/20 text-signal-cyan'
                      : 'text-slate-400 hover:text-slate-200'
                  }`}
                >
                  Compiled Context &amp; CAS Pages (
                  {compileResult?.compiledMessages.length ?? 0})
                </button>
              </div>

              <div className="flex flex-wrap gap-1">
                {compileResult?.passesApplied.map((p) => (
                  <span
                    key={p}
                    className="rounded border border-emerald-500/30 bg-emerald-950/30 px-1.5 py-0.5 text-[10px] text-emerald-300"
                  >
                    {p}
                  </span>
                ))}
              </div>
            </div>

            <div className="flex-1 overflow-y-auto p-3 space-y-2 text-xs">
              {leftCompilerTab === 'passes' ? (
                compileResult && compileResult.diffs.length > 0 ? (
                  compileResult.diffs.map((d, idx) => {
                    const isOpen = Boolean(openPassIndices[idx]);
                    return (
                      <div
                        key={`${d.passName}-${idx}`}
                        className="rounded-lg border border-space-750 bg-space-950/90 overflow-hidden"
                      >
                        <button
                          type="button"
                          onClick={() =>
                            setOpenPassIndices((prev) => ({
                              ...prev,
                              [idx]: !prev[idx],
                            }))
                          }
                          className="flex w-full items-center justify-between px-3 py-2 text-left hover:bg-space-900"
                        >
                          <div className="flex items-center gap-2 min-w-0">
                            {isOpen ? (
                              <ChevronDown className="h-3.5 w-3.5 shrink-0 text-signal-cyan" />
                            ) : (
                              <ChevronRight className="h-3.5 w-3.5 shrink-0 text-slate-400" />
                            )}
                            <span className="rounded bg-cyan-500/15 px-1.5 py-0.5 text-[10px] font-bold text-signal-cyan">
                              {d.passName}
                            </span>
                            {d.step > 0 && (
                              <span className="text-[10px] text-slate-400">
                                S#{d.step}
                              </span>
                            )}
                            <span className="truncate font-semibold text-slate-200">
                              {d.target || d.reason}
                            </span>
                          </div>
                          <span className="shrink-0 text-[11px] font-bold text-signal-emerald tabular-nums">
                            -{formatTokens(d.savedTokens)} tok
                          </span>
                        </button>

                        {isOpen && (
                          <div className="border-t border-space-800 p-2.5 space-y-2 text-[11px]">
                            {d.reason && (
                              <div className="text-slate-400">{d.reason}</div>
                            )}
                            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                              <div className="rounded border border-rose-500/30 bg-rose-950/15 p-2">
                                <div className="mb-1 text-[10px] font-bold text-rose-300">
                                  - BEFORE ({d.tokensBefore} tok)
                                </div>
                                <pre className="max-h-28 overflow-auto whitespace-pre-wrap text-[10px] text-rose-100/90">
                                  {d.beforePreview || '(raw unoptimized block)'}
                                </pre>
                              </div>
                              <div className="rounded border border-emerald-500/30 bg-emerald-950/15 p-2">
                                <div className="mb-1 text-[10px] font-bold text-emerald-300">
                                  + AFTER ({d.tokensAfter} tok)
                                </div>
                                <pre className="max-h-28 overflow-auto whitespace-pre-wrap text-[10px] text-emerald-100/90">
                                  {d.afterPreview || '(eliminated / folded tombstone)'}
                                </pre>
                              </div>
                            </div>
                          </div>
                        )}
                      </div>
                    );
                  })
                ) : (
                  <div className="rounded-lg border border-space-800 bg-space-950/70 p-6 text-center text-slate-400">
                    {optLevel === 'O0'
                      ? 'Baseline -O0 selected (zero compiler passes applied). Switch to -O1 / -O2 / -O3 above to execute live ContextCC optimizations in WASM!'
                      : 'No pass transformation diffs triggered on this trajectory.'}
                  </div>
                )
              ) : (
                /* 编译后的系统提示词、虚拟页表目录与消息窗口 */
                <div className="space-y-2.5">
                  {compileResult && compileResult.pageDirectory.length > 0 && (
                    <div className="rounded-lg border border-violet-500/35 bg-violet-950/15 p-2.5">
                      <div className="mb-1.5 flex items-center gap-1.5 text-[10px] font-bold uppercase text-violet-300">
                        <Layers className="h-3.5 w-3.5" />
                        <span>
                          VirtualPageSwap CAS Page Directory (
                          {compileResult.pageDirectory.length} cold pages)
                        </span>
                      </div>
                      <div className="space-y-1">
                        {compileResult.pageDirectory.map((pg) => (
                          <div
                            key={pg.pageId}
                            className="flex items-center justify-between rounded bg-space-950/90 px-2 py-1 text-[10px]"
                          >
                            <span className="truncate text-violet-200">
                              [{pg.pageId}] {pg.resourceKey} — {pg.summary}
                            </span>
                            <span className="shrink-0 text-slate-400 tabular-nums">
                              {pg.originalTokens} tok swapped
                            </span>
                          </div>
                        ))}
                      </div>
                    </div>
                  )}

                  {compileResult?.compiledSystemPrompt && (
                    <div className="rounded-lg border border-cyan-500/30 bg-space-950 p-2.5">
                      <div className="mb-1 text-[10px] font-bold text-signal-cyan">
                        COMPILED CANONICAL SYSTEM PROMPT ({optLevel})
                      </div>
                      <pre className="max-h-28 overflow-auto whitespace-pre-wrap text-[10px] text-slate-200">
                        {compileResult.compiledSystemPrompt}
                      </pre>
                    </div>
                  )}

                  {compileResult?.compiledMessages.map((m, i) => (
                    <div
                      key={i}
                      className="rounded-lg border border-space-750 bg-space-950/80 p-2"
                    >
                      <div className="mb-1 text-[10px] font-bold uppercase text-slate-400">
                        #{i + 1} {m.role} {m.toolName ? `(${m.toolName})` : ''}
                      </div>
                      <pre className="max-h-24 overflow-auto whitespace-pre-wrap text-[10px] text-slate-200">
                        {m.content}
                      </pre>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </section>

          {/* 右下（6 列）：Context IR Def-Use 节点依赖图 */}
          <section className="lg:col-span-6 flex min-h-0 flex-col overflow-hidden bg-space-900/60">
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-space-800 bg-space-950/60 px-3.5 py-1.5 text-xs">
              <div className="flex items-center gap-1.5">
                <Network className="h-3.5 w-3.5 text-signal-amber" />
                <span className="font-bold text-slate-100">
                  CONTEXT IR DEF-USE DEPENDENCY GRAPH (
                  {compileResult?.irNodes.length ?? 0} blocks /{' '}
                  {compileResult?.irEdges.length ?? 0} edges)
                </span>
              </div>
              <div className="flex items-center gap-2 text-[10px]">
                <span className="text-emerald-300">● Hoisted</span>
                <span className="text-rose-300">● Eliminated</span>
                <span className="text-amber-300">● Folded</span>
                <span className="text-violet-300">● Paged</span>
              </div>
            </div>

            <div className="flex-1 overflow-auto bg-blueprint-grid p-2">
              {irGraphLayout.positioned.length > 0 ? (
                <svg
                  width={irGraphLayout.width}
                  height={irGraphLayout.height}
                  viewBox={`0 0 ${irGraphLayout.width} ${irGraphLayout.height}`}
                  className="mx-auto select-none"
                >
                  {/* IR Def-Use 依赖有向边 */}
                  {irGraphLayout.edges.map((edge, idx) => {
                    const src = irGraphLayout.posMap[edge.from];
                    const dst = irGraphLayout.posMap[edge.to];
                    if (!src || !dst) return null;
                    const midY = (src.cy + dst.cy) / 2;
                    const strokeColor =
                      edge.kind.includes('overwrite') || edge.kind.includes('kill')
                        ? '#FF4D6A'
                        : edge.kind.includes('fold')
                          ? '#FFB020'
                          : '#00E5FF';
                    return (
                      <path
                        key={`${edge.from}-${edge.to}-${idx}`}
                        d={`M ${src.cx} ${src.cy} C ${src.cx} ${midY}, ${dst.cx} ${midY}, ${dst.cx} ${dst.cy}`}
                        fill="none"
                        stroke={strokeColor}
                        strokeOpacity={0.5}
                        strokeWidth={1.6}
                        strokeDasharray={
                          edge.kind.includes('overwrite') ? '4 3' : undefined
                        }
                      />
                    );
                  })}

                  {/* IR 基本块节点 */}
                  {irGraphLayout.positioned.map(({ node, x, y }) => {
                    const meta = getIRStatusMeta(node.status);
                    const isSel = selectedIRNode?.id === node.id;
                    return (
                      <g
                        key={node.id}
                        transform={`translate(${x}, ${y})`}
                        onClick={() => setSelectedIRNodeId(node.id)}
                        className="cursor-pointer"
                      >
                        <rect
                          width={irGraphLayout.cardW}
                          height={irGraphLayout.cardH}
                          rx={7}
                          fill="#0B0E14"
                          stroke={isSel ? '#FFFFFF' : meta.stroke}
                          strokeWidth={isSel ? 2 : 1.3}
                        />
                        <rect
                          width={irGraphLayout.cardW}
                          height={18}
                          rx={7}
                          fill={meta.fill}
                        />
                        <text
                          x={8}
                          y={12.5}
                          fill={meta.stroke}
                          fontSize="9.5"
                          fontWeight="700"
                          fontFamily="JetBrains Mono, monospace"
                        >
                          {node.kind} • S#{node.step}
                        </text>
                        <text
                          x={irGraphLayout.cardW - 8}
                          y={12.5}
                          textAnchor="end"
                          fill="#CBD5E1"
                          fontSize="8.5"
                          fontFamily="JetBrains Mono, monospace"
                        >
                          {node.status.toUpperCase()}
                        </text>
                        <text
                          x={8}
                          y={32}
                          fill="#E2E8F0"
                          fontSize="9.5"
                          fontFamily="JetBrains Mono, monospace"
                        >
                          {(node.resourceKey || node.id).slice(0, 24)}
                        </text>
                        <text
                          x={8}
                          y={46}
                          fill="#94A3B8"
                          fontSize="8.5"
                          fontFamily="JetBrains Mono, monospace"
                        >
                          {node.originalTokens} → {node.compiledTokens} tok
                          {node.passApplied ? ` [${node.passApplied}]` : ''}
                        </text>
                      </g>
                    );
                  })}
                </svg>
              ) : (
                <div className="py-10 text-center text-xs text-slate-500">
                  No IR nodes generated for current branch.
                </div>
              )}
            </div>

            {/* 底部选中 IR 节点属性条 */}
            {selectedIRNode && (
              <div className="flex flex-wrap items-center justify-between gap-2 border-t border-space-800 bg-space-950 px-3.5 py-2 text-[11px]">
                <div className="flex items-center gap-2 min-w-0">
                  <span
                    className={`rounded border px-1.5 py-0.5 text-[10px] font-bold ${
                      getIRStatusMeta(selectedIRNode.status).badge
                    }`}
                  >
                    {selectedIRNode.status}
                  </span>
                  <span className="font-bold text-slate-200">
                    {selectedIRNode.kind}
                  </span>
                  <span className="truncate text-slate-400">
                    {selectedIRNode.resourceKey || selectedIRNode.preview}
                  </span>
                </div>
                <div className="text-slate-400 tabular-nums">
                  Hash:{shortHash(selectedIRNode.contentHash, 8)} •{' '}
                  {selectedIRNode.originalTokens}→{selectedIRNode.compiledTokens} tok
                </div>
              </div>
            )}
          </section>
        </div>
      </div>
    </div>
  );
};
