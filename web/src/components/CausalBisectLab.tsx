// 视图 4：CausalBisectLab — 两阶段因果二分实验室
// 1. Temporal Binary Search 二分探测轨迹（Low / Mid / High 区间收敛图与 PASS/FAIL 判定）
// 2. Context Delta Debugging (ddmin) 最小致错上下文子集（Minimal Poison Blocks vs 已排除无害块）
// 3. 各步 Causal Responsibility Score (CRS) 排名柱状图（支持按 CRS 降序或时间序检视，一键跳转致错步）

import React, { useMemo, useState } from 'react';
import {
  AlertOctagon,
  BarChart3,
  Biohazard,
  CheckCircle2,
  Crosshair,
  LocateFixed,
  RefreshCw,
  Search,
  XCircle,
} from 'lucide-react';
import type {
  BranchInfo,
  CausalBisectResult,
} from '../types/chronodag';
import { formatTokens } from '../utils/dagUtils';

interface CausalBisectLabProps {
  branches: BranchInfo[];
  targetBranch: string;
  bisectResult: CausalBisectResult | null;
  bisectNotice?: string;
  totalBranchSteps: number;
  isBisecting: boolean;
  onSelectTargetBranch: (branchName: string) => void;
  onRerunBisect: () => void;
  onJumpToCulprit: (nodeId: string, branchName: string) => void;
}

export const CausalBisectLab: React.FC<CausalBisectLabProps> = ({
  branches,
  targetBranch,
  bisectResult,
  bisectNotice,
  totalBranchSteps,
  isBisecting,
  onSelectTargetBranch,
  onRerunBisect,
  onJumpToCulprit,
}) => {
  const [crsSortMode, setCrsSortMode] = useState<'rank' | 'step'>('rank');
  const [showCleanBlocks, setShowCleanBlocks] = useState<boolean>(false);

  const maxStepBound = useMemo(() => {
    if (!bisectResult) return Math.max(1, totalBranchSteps);
    const maxFromSearch = bisectResult.searchSteps.reduce(
      (m, s) => Math.max(m, s.high, s.mid),
      0
    );
    return Math.max(1, totalBranchSteps, maxFromSearch);
  }, [bisectResult, totalBranchSteps]);

  const poisonBlocks = useMemo(() => {
    if (!bisectResult) return [];
    const idSet = new Set(bisectResult.minimalPoisonBlockIds);
    return bisectResult.ablationBlocks.filter(
      (b) => b.isPoison || idSet.has(b.blockId)
    );
  }, [bisectResult]);

  const benignBlocks = useMemo(() => {
    if (!bisectResult) return [];
    const idSet = new Set(bisectResult.minimalPoisonBlockIds);
    return bisectResult.ablationBlocks.filter(
      (b) => !b.isPoison && !idSet.has(b.blockId)
    );
  }, [bisectResult]);

  const sortedCRS = useMemo(() => {
    if (!bisectResult) return [];
    const copy = [...bisectResult.crsScores];
    if (crsSortMode === 'rank') {
      return copy.sort((a, b) => b.score - a.score || a.step - b.step);
    }
    return copy.sort((a, b) => a.step - b.step);
  }, [bisectResult, crsSortMode]);

  const maxCRS = useMemo(() => {
    if (sortedCRS.length === 0) return 1;
    return Math.max(0.01, ...sortedCRS.map((c) => c.score));
  }, [sortedCRS]);

  return (
    <div className="flex h-full min-h-0 flex-col overflow-hidden font-mono">
      {/* 顶部控制与致错元凶锁定横幅 */}
      <div className="shrink-0 border-b border-space-800 bg-space-900/90 px-4 py-3">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2.5">
            <div className="flex items-center gap-2">
              <Crosshair className="h-4 w-4 text-signal-crimson" />
              <span className="text-xs font-bold tracking-wider text-white">
                CAUSAL BISECT &amp; DELTA DEBUGGING LAB
              </span>
            </div>

            <div className="flex items-center gap-1.5 rounded-lg border border-space-700 bg-space-950 px-2.5 py-1 text-xs">
              <span className="text-slate-400">Target Branch:</span>
              <select
                aria-label="Bisect Target Branch"
                value={targetBranch}
                onChange={(e) => onSelectTargetBranch(e.target.value)}
                className="bg-transparent font-semibold text-signal-crimson focus:outline-none"
              >
                {branches.map((b) => (
                  <option key={b.name} value={b.name} className="bg-space-900 text-slate-100">
                    {b.name} [{b.status.toUpperCase()}]
                  </option>
                ))}
              </select>
            </div>

            <button
              type="button"
              onClick={onRerunBisect}
              disabled={isBisecting}
              className="flex items-center gap-1.5 rounded-lg border border-cyan-500/40 bg-cyan-500/15 px-2.5 py-1 text-xs font-semibold text-signal-cyan transition hover:bg-cyan-500/25 disabled:opacity-50"
            >
              <RefreshCw
                className={`h-3.5 w-3.5 ${isBisecting ? 'animate-spin' : ''}`}
              />
              <span>Run WASM Bisect</span>
            </button>
          </div>

          {bisectResult && (
            <div className="flex items-center gap-2 text-xs tabular-nums">
              <span className="rounded border border-emerald-500/30 bg-emerald-950/25 px-2.5 py-1 text-emerald-300">
                O(log N) Converged in {bisectResult.searchSteps.length} probes
              </span>
              <span className="rounded border border-rose-500/35 bg-rose-950/30 px-2.5 py-1 text-rose-200">
                Poison Subset: {poisonBlocks.length}/
                {Math.max(poisonBlocks.length, bisectResult.ablationBlocks.length)} blocks
              </span>
            </div>
          )}
        </div>

        {/* 致错节点锁定高亮通告卡 */}
        {bisectResult && bisectResult.culpritNodeId && (
          <div className="mt-3 flex flex-wrap items-center justify-between gap-3 rounded-xl border border-rose-500/45 bg-gradient-to-r from-rose-950/45 via-space-950 to-space-900 px-4 py-2.5 shadow-glow-crimson">
            <div className="flex items-start gap-3">
              <AlertOctagon className="mt-0.5 h-5 w-5 shrink-0 text-signal-crimson" />
              <div>
                <div className="flex flex-wrap items-center gap-2 text-xs">
                  <span className="rounded bg-rose-500/25 px-2 py-0.5 font-bold text-rose-200">
                    ROOT-CAUSE CULPRIT LOCKED
                  </span>
                  <span className="font-bold text-white">
                    Step #{bisectResult.culpritStep} ({bisectResult.culpritNodeId})
                  </span>
                  {bisectResult.culpritLabel && (
                    <span className="text-amber-300">
                      — {bisectResult.culpritLabel}
                    </span>
                  )}
                </div>
                {bisectResult.summary && (
                  <p className="mt-1 text-[11px] text-slate-300">
                    {bisectResult.summary}
                  </p>
                )}
              </div>
            </div>

            <button
              type="button"
              onClick={() =>
                onJumpToCulprit(
                  bisectResult.culpritNodeId,
                  bisectResult.failedBranch || targetBranch
                )
              }
              className="flex items-center gap-1.5 rounded-lg border border-rose-400/60 bg-rose-500/20 px-3 py-1.5 text-xs font-bold text-rose-100 transition hover:bg-rose-500/35"
            >
              <LocateFixed className="h-3.5 w-3.5" />
              <span>Inspect Culprit in Time-Travel →</span>
            </button>
          </div>
        )}
      </div>

      {/* 下方三大分析面板：二分搜索轨迹 | 最小致错上下文子集 (ddmin) | CRS 因果责任柱状图 */}
      {!bisectResult ? (
        <div className="flex flex-1 flex-col items-center justify-center gap-2 p-6 text-center text-xs text-slate-400">
          {isBisecting ? (
            <span>Executing 2-Phase Causal Bisect &amp; ddmin Ablation in Go WASM...</span>
          ) : bisectNotice ? (
            <div className="max-w-md rounded-xl border border-emerald-500/35 bg-emerald-950/20 px-5 py-4">
              <div className="flex items-center justify-center gap-2 font-bold text-signal-emerald">
                <CheckCircle2 className="h-4 w-4" />
                <span>NO FAILURE SIGNAL ON BRANCH &ldquo;{targetBranch}&rdquo;</span>
              </div>
              <p className="mt-2 text-[11px] text-slate-300">{bisectNotice}</p>
              <p className="mt-1 text-[10px] text-slate-400">
                Select a FAILED branch in the Target Branch selector above to inspect its temporal binary search and minimal poison context blocks.
              </p>
            </div>
          ) : (
            <span>Select a branch to run Causal Bisect analysis.</span>
          )}
        </div>
      ) : (
        <div className="grid min-h-0 flex-1 grid-cols-1 lg:grid-cols-12 divide-y lg:divide-y-0 lg:divide-x divide-space-800 overflow-hidden">
          {/* 左栏（4 列）：Temporal Binary Search Low / Mid / High 判定轨迹 */}
          <section className="lg:col-span-4 flex min-h-0 flex-col overflow-hidden bg-space-900/40">
            <div className="flex items-center justify-between border-b border-space-800 bg-space-950/70 px-3.5 py-2">
              <div className="flex items-center gap-2">
                <Search className="h-4 w-4 text-signal-cyan" />
                <span className="text-xs font-bold text-slate-100">
                  PHASE 1: TEMPORAL BISECT (LOW/MID/HIGH)
                </span>
              </div>
              <span className="text-[10px] text-slate-400 tabular-nums">
                {bisectResult.searchSteps.length} iterations
              </span>
            </div>

            <div className="flex-1 overflow-y-auto p-3 space-y-2.5 text-xs">
              {bisectResult.searchSteps.map((st) => {
                const leftPct = Math.max(
                  0,
                  ((st.low - 1) / Math.max(1, maxStepBound)) * 100
                );
                const widthPct = Math.max(
                  3,
                  ((st.high - st.low + 1) / Math.max(1, maxStepBound)) * 100
                );
                const midPct = Math.min(
                  98,
                  Math.max(1, ((st.mid - 0.5) / Math.max(1, maxStepBound)) * 100)
                );

                return (
                  <div
                    key={st.iteration}
                    onClick={() =>
                      st.testedNodeId &&
                      onJumpToCulprit(st.testedNodeId, targetBranch)
                    }
                    className="cursor-pointer rounded-lg border border-space-750 bg-space-950/90 p-3 transition hover:border-cyan-400/50"
                  >
                    <div className="flex items-center justify-between">
                      <div className="flex items-center gap-2">
                        <span className="rounded bg-space-800 px-1.5 py-0.5 text-[10px] font-bold text-signal-cyan">
                          PROBE #{st.iteration}
                        </span>
                        <span className="text-[11px] font-semibold text-slate-200 tabular-nums">
                          [{st.low} .. <strong className="text-amber-300">{st.mid}</strong> ..{' '}
                          {st.high}]
                        </span>
                      </div>

                      <span
                        className={`inline-flex items-center gap-1 rounded px-2 py-0.5 text-[10px] font-bold uppercase ${
                          st.passed
                            ? 'bg-emerald-500/20 text-signal-emerald'
                            : 'bg-rose-500/20 text-signal-crimson'
                        }`}
                      >
                        {st.passed ? (
                          <CheckCircle2 className="h-3 w-3" />
                        ) : (
                          <XCircle className="h-3 w-3" />
                        )}
                        {st.verdict}
                      </span>
                    </div>

                    {/* 可视化搜索收敛区间尺 */}
                    <div className="relative mt-2.5 h-3.5 w-full overflow-hidden rounded-full border border-space-800 bg-space-900">
                      <div
                        style={{
                          left: `${leftPct}%`,
                          width: `${Math.min(100 - leftPct, widthPct)}%`,
                        }}
                        className="absolute top-0 h-full bg-cyan-500/25 border-x border-cyan-400/60"
                      />
                      <div
                        style={{ left: `${midPct}%` }}
                        className={`absolute top-0 h-full w-2 -translate-x-1/2 rounded-full ${
                          st.passed ? 'bg-signal-emerald' : 'bg-signal-crimson'
                        }`}
                        title={`Probed Mid Step #${st.mid}`}
                      />
                    </div>

                    <div className="mt-2 flex items-center justify-between text-[10px] text-slate-400">
                      <span>Node: {st.testedNodeId || `step-${st.mid}`}</span>
                      <span>
                        {st.passed ? `Advance Low → ${st.mid + 1}` : `Shrink High → ${st.mid}`}
                      </span>
                    </div>
                    {st.reason && (
                      <div className="mt-1 text-[11px] text-slate-300">
                        {st.reason}
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
          </section>

          {/* 中栏（4 列）：Phase 2 Context Delta Debugging (ddmin) 最小致错上下文子集 */}
          <section className="lg:col-span-4 flex min-h-0 flex-col overflow-hidden bg-space-900/50">
            <div className="flex items-center justify-between border-b border-space-800 bg-space-950/70 px-3.5 py-2">
              <div className="flex items-center gap-2">
                <Biohazard className="h-4 w-4 text-signal-amber" />
                <span className="text-xs font-bold text-slate-100">
                  PHASE 2: MINIMAL POISON BLOCKS (ddmin)
                </span>
              </div>
              <button
                type="button"
                onClick={() => setShowCleanBlocks((v) => !v)}
                className="rounded border border-space-700 bg-space-900 px-2 py-0.5 text-[10px] text-slate-300 hover:text-white"
              >
                {showCleanBlocks
                  ? 'Hide Clean'
                  : `Show Clean (${benignBlocks.length})`}
              </button>
            </div>

            <div className="flex-1 overflow-y-auto p-3 space-y-2.5 text-xs">
              <div className="rounded-lg border border-amber-500/25 bg-amber-950/15 px-3 py-2 text-[11px] text-amber-200/90">
                Delta Debugging (<code className="text-white">ddmin</code>) isolated{' '}
                <strong>{poisonBlocks.length}</strong> minimal poison block(s) out of{' '}
                <strong>{bisectResult.ablationBlocks.length}</strong> context segments required to reproduce the failure deterministically.
              </div>

              {poisonBlocks.map((blk) => (
                <div
                  key={blk.blockId}
                  className="rounded-lg border border-rose-500/45 bg-rose-950/20 p-3 shadow-glow-crimson"
                >
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center gap-1.5">
                      <span className="rounded bg-rose-500/30 px-1.5 py-0.5 text-[10px] font-bold text-rose-200">
                        POISON
                      </span>
                      <span className="font-bold text-white">{blk.blockId}</span>
                      <span className="text-[10px] text-amber-300">
                        [{blk.kind} @ S#{blk.sourceStep}]
                      </span>
                    </div>
                    <span className="text-[10px] font-bold text-rose-300 tabular-nums">
                      Impact {(blk.impactScore * 100).toFixed(0)}% •{' '}
                      {formatTokens(blk.tokens)} tok
                    </span>
                  </div>
                  <pre className="mt-2 max-h-36 overflow-auto whitespace-pre-wrap rounded bg-space-950/90 p-2 text-[11px] leading-relaxed text-rose-100">
                    {blk.preview}
                  </pre>
                </div>
              ))}

              {showCleanBlocks &&
                benignBlocks.map((blk) => (
                  <div
                    key={blk.blockId}
                    className="rounded-lg border border-space-800 bg-space-950/60 p-2.5 opacity-75"
                  >
                    <div className="flex items-center justify-between text-[11px]">
                      <span className="text-emerald-300">
                        ✓ CLEAN [{blk.blockId}] {blk.kind} @ S#{blk.sourceStep}
                      </span>
                      <span className="text-[10px] text-slate-500 tabular-nums">
                        {formatTokens(blk.tokens)} tok
                      </span>
                    </div>
                    <div className="mt-1 truncate text-[10px] text-slate-400">
                      {blk.preview}
                    </div>
                  </div>
                ))}
            </div>
          </section>

          {/* 右栏（4 列）：Causal Responsibility Score (CRS) 排名柱状图 */}
          <section className="lg:col-span-4 flex min-h-0 flex-col overflow-hidden bg-space-900/40">
            <div className="flex items-center justify-between border-b border-space-800 bg-space-950/70 px-3.5 py-2">
              <div className="flex items-center gap-2">
                <BarChart3 className="h-4 w-4 text-signal-emerald" />
                <span className="text-xs font-bold text-slate-100">
                  CAUSAL RESPONSIBILITY SCORE (CRS)
                </span>
              </div>
              <div className="flex items-center gap-1 rounded border border-space-750 bg-space-900 p-0.5 text-[10px]">
                <button
                  type="button"
                  onClick={() => setCrsSortMode('rank')}
                  className={`rounded px-1.5 py-0.5 font-semibold ${
                    crsSortMode === 'rank'
                      ? 'bg-cyan-500/20 text-signal-cyan'
                      : 'text-slate-400'
                  }`}
                >
                  Top CRS
                </button>
                <button
                  type="button"
                  onClick={() => setCrsSortMode('step')}
                  className={`rounded px-1.5 py-0.5 font-semibold ${
                    crsSortMode === 'step'
                      ? 'bg-cyan-500/20 text-signal-cyan'
                      : 'text-slate-400'
                  }`}
                >
                  By Step
                </button>
              </div>
            </div>

            <div className="flex-1 overflow-y-auto p-3 space-y-2 text-xs">
              {sortedCRS.map((entry, idx) => {
                const barPct = Math.max(
                  2,
                  Math.min(100, (entry.score / maxCRS) * 100)
                );
                const isCulprit =
                  entry.nodeId === bisectResult.culpritNodeId ||
                  entry.step === bisectResult.culpritStep;
                const barGradient =
                  isCulprit || entry.score >= 0.65
                    ? 'from-rose-600 to-signal-crimson'
                    : entry.score >= 0.3
                      ? 'from-amber-600 to-signal-amber'
                      : 'from-cyan-700 to-signal-cyan';

                return (
                  <div
                    key={`${entry.nodeId}-${entry.step}`}
                    onClick={() =>
                      entry.nodeId &&
                      onJumpToCulprit(entry.nodeId, targetBranch)
                    }
                    className={`cursor-pointer rounded-lg border p-2.5 transition ${
                      isCulprit
                        ? 'border-rose-500/50 bg-rose-950/20'
                        : 'border-space-800 bg-space-950/70 hover:border-space-600'
                    }`}
                  >
                    <div className="flex items-center justify-between gap-2 text-[11px]">
                      <div className="flex min-w-0 items-center gap-1.5">
                        {crsSortMode === 'rank' && (
                          <span className="text-[10px] font-bold text-slate-500 tabular-nums">
                            #{idx + 1}
                          </span>
                        )}
                        <span className="rounded bg-space-850 px-1.5 py-0.2 text-[10px] font-bold text-slate-200 tabular-nums">
                          S#{entry.step}
                        </span>
                        <span className="truncate font-semibold text-slate-200">
                          {entry.label}
                        </span>
                      </div>
                      <span
                        className={`shrink-0 font-bold tabular-nums ${
                          isCulprit || entry.score >= 0.65
                            ? 'text-signal-crimson'
                            : entry.score >= 0.3
                              ? 'text-signal-amber'
                              : 'text-signal-cyan'
                        }`}
                      >
                        CRS {entry.score.toFixed(3)}
                      </span>
                    </div>

                    {/* CRS 排名柱状条 */}
                    <div className="mt-1.5 h-2.5 w-full overflow-hidden rounded-full bg-space-900">
                      <div
                        style={{ width: `${barPct}%` }}
                        className={`h-full rounded-full bg-gradient-to-r ${barGradient} transition-all`}
                      />
                    </div>

                    {entry.reason && (
                      <div className="mt-1 text-[10px] text-slate-400">
                        {entry.reason}
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
          </section>
        </div>
      )}
    </div>
  );
};
