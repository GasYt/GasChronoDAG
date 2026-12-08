// 视图 1：MultiverseGraph — 交互式 SVG 平行宇宙 DAG 拓扑图 + 一键反事实 Fork + 双宇宙并排 Diff 对比面板

import React, { useEffect, useMemo, useState } from 'react';
import {
  AlertTriangle,
  CheckCircle2,
  Columns,
  GitBranch,
  GitFork,
  LocateFixed,
  Play,
  Plus,
  Sparkles,
  X,
  Zap,
  ZoomIn,
  ZoomOut,
} from 'lucide-react';
import type {
  DAGTopology,
  ExecutionNode,
  FSDiffEntry,
  MutationKind,
  MutationSpec,
} from '../types/chronodag';
import {
  computeBranchComparison,
  computeMultiverseLayout,
  formatTokens,
  formatUSD,
  getBranchTimeline,
  getNodeKindMeta,
  getOrderedBranches,
  shortHash,
} from '../utils/dagUtils';
import { wasmBridge } from '../bridge/wasmBridge';
import { UnifiedDiffBlock } from './UnifiedDiffBlock';

interface MultiverseGraphProps {
  capsuleId: string;
  dag: DAGTopology;
  activeBranch: string;
  selectedNodeId: string;
  bustNodeIds: Set<string>;
  onSelectNode: (node: ExecutionNode) => void;
  onSelectBranch: (branchName: string) => void;
  onForkBranch: (
    fromNodeId: string,
    newBranchName: string,
    mutation: MutationSpec
  ) => Promise<void>;
  onInspectInTimeTravel: () => void;
}

export const MultiverseGraph: React.FC<MultiverseGraphProps> = ({
  capsuleId,
  dag,
  activeBranch,
  selectedNodeId,
  bustNodeIds,
  onSelectNode,
  onSelectBranch,
  onForkBranch,
  onInspectInTimeTravel,
}) => {
  const [zoom, setZoom] = useState<number>(1);
  const [showCompare, setShowCompare] = useState<boolean>(false);
  const [compareBranchA, setCompareBranchA] = useState<string>('');
  const [compareBranchB, setCompareBranchB] = useState<string>('');
  const [universeDiffs, setUniverseDiffs] = useState<FSDiffEntry[]>([]);
  const [selectedDiffPath, setSelectedDiffPath] = useState<string>('');
  const [diffLoading, setDiffLoading] = useState<boolean>(false);

  // Fork 弹窗状态
  const [forkModalOpen, setForkModalOpen] = useState<boolean>(false);
  const [forkFromId, setForkFromId] = useState<string>('');
  const [newBranchName, setNewBranchName] = useState<string>('');
  const [mutationKind, setMutationKind] = useState<MutationKind>('prompt_edit');
  const [mutationTarget, setMutationTarget] = useState<string>('system_prompt');
  const [mutationBefore, setMutationBefore] = useState<string>('');
  const [mutationAfter, setMutationAfter] = useState<string>('');
  const [mutationNote, setMutationNote] = useState<string>('');
  const [forkError, setForkError] = useState<string>('');
  const [forkBusy, setForkBusy] = useState<boolean>(false);

  const layout = useMemo(() => computeMultiverseLayout(dag), [dag]);
  const orderedBranches = useMemo(() => getOrderedBranches(dag), [dag]);
  const selectedNode = dag.nodes[selectedNodeId] || null;
  const activeTimelineIds = useMemo(() => {
    return new Set(getBranchTimeline(dag, activeBranch).map((n) => n.id));
  }, [dag, activeBranch]);

  // 初始化双宇宙对比的默认分支 A 与 B
  useEffect(() => {
    if (orderedBranches.length === 0) return;
    const first = orderedBranches[0].name;
    const second =
      orderedBranches.length > 1 ? orderedBranches[1].name : orderedBranches[0].name;
    setCompareBranchA((prev) =>
      prev && dag.branches[prev] ? prev : first
    );
    setCompareBranchB((prev) =>
      prev && dag.branches[prev] && prev !== first ? prev : second
    );
  }, [dag, orderedBranches]);

  // 双宇宙对比开启时，实时调用 WASM diffFS(capsuleId, headA, headB)
  useEffect(() => {
    if (!showCompare || !capsuleId) return;
    const bA = dag.branches[compareBranchA];
    const bB = dag.branches[compareBranchB];
    if (!bA || !bB || !bA.headNodeId || !bB.headNodeId) {
      setUniverseDiffs([]);
      return;
    }
    let cancelled = false;
    setDiffLoading(true);
    wasmBridge
      .diffFS(capsuleId, bA.headNodeId, bB.headNodeId)
      .then((entries) => {
        if (cancelled) return;
        setUniverseDiffs(entries);
        setSelectedDiffPath(entries[0]?.path || '');
      })
      .catch(() => {
        if (!cancelled) setUniverseDiffs([]);
      })
      .finally(() => {
        if (!cancelled) setDiffLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [showCompare, capsuleId, dag, compareBranchA, compareBranchB]);

  // 根据选中的分叉节点与变异模式自动提取真实上下文填充表单
  const openForkDrawer = (targetNode: ExecutionNode | null, presetKind?: MutationKind) => {
    const node = targetNode || selectedNode || Object.values(dag.nodes)[0];
    if (!node) return;
    const kind = presetKind || 'prompt_edit';
    setForkFromId(node.id);
    setMutationKind(kind);
    const suffix = Object.keys(dag.branches).length + 1;
    setNewBranchName(`universe-s${node.step}-u${suffix}`);
    setForkError('');
    populateMutationDefaults(node, kind);
    setForkModalOpen(true);
  };

  const populateMutationDefaults = (node: ExecutionNode, kind: MutationKind) => {
    // 回溯找到最近的 LLM 或 MCP 快照以提取真实原始载荷
    let cur: ExecutionNode | undefined = node;
    let nearestLLM = node.llm;
    let nearestMCP = node.mcp;
    const guard = new Set<string>();
    while (cur && (!nearestLLM || !nearestMCP) && !guard.has(cur.id)) {
      guard.add(cur.id);
      if (!nearestLLM && cur.llm) nearestLLM = cur.llm;
      if (!nearestMCP && cur.mcp) nearestMCP = cur.mcp;
      cur = cur.parentId ? dag.nodes[cur.parentId] : undefined;
    }

    if (kind === 'prompt_edit') {
      const sys =
        nearestLLM?.systemPrompt ||
        nearestLLM?.messages[nearestLLM.messages.length - 1]?.content ||
        node.label;
      setMutationTarget('system_prompt');
      setMutationBefore(sys.slice(0, 360));
      setMutationAfter(
        `${sys.slice(0, 300)}\n[COUNTERFACTUAL DIRECTIVE]: Pin canonical config & verify schema invariant before commit.`
      );
      setMutationNote(`Counterfactual prompt intervention at Step #${node.step}`);
    } else if (kind === 'tool_override') {
      const tName =
        nearestMCP?.toolName ||
        nearestLLM?.toolCalls?.[0]?.name ||
        'read_file';
      const beforeRes =
        nearestMCP?.result ||
        nearestLLM?.toolCalls?.[0]?.arguments ||
        '{"status":"stale_cache"}';
      setMutationTarget(tName);
      setMutationBefore(beforeRes.slice(0, 320));
      setMutationAfter(
        '{"status":"overridden_clean","verified":true,"note":"Counterfactual deterministic mock"}'
      );
      setMutationNote(`Deterministic MCP tool override (${tName}) at Step #${node.step}`);
    } else if (kind === 'context_compile') {
      setMutationTarget('ContextCC:O3');
      setMutationBefore('O0 (Raw unoptimized context trajectory)');
      setMutationAfter(
        'O3 (CanonicalPrefixHoist + DeadReadElimination + FailedLoopFolding + VirtualPageSwap)'
      );
      setMutationNote(`Compile & compact context IR (-O3) from Step #${node.step}`);
    }
  };

  const handleConfirmFork = async (e: React.FormEvent) => {
    e.preventDefault();
    const cleanName = newBranchName.trim().replace(/\s+/g, '-');
    if (!cleanName) {
      setForkError('Branch name is required.');
      return;
    }
    if (dag.branches[cleanName]) {
      setForkError(`Universe "${cleanName}" already exists in this capsule.`);
      return;
    }
    setForkBusy(true);
    setForkError('');
    try {
      await onForkBranch(forkFromId, cleanName, {
        kind: mutationKind,
        target: mutationTarget.trim() || mutationKind,
        before: mutationBefore,
        after: mutationAfter,
        note: mutationNote,
      });
      setForkModalOpen(false);
    } catch (err) {
      setForkError((err as Error).message);
    } finally {
      setForkBusy(false);
    }
  };

  const comparison = useMemo(
    () =>
      showCompare
        ? computeBranchComparison(dag, compareBranchA, compareBranchB)
        : null,
    [showCompare, dag, compareBranchA, compareBranchB]
  );

  const activeDiffEntry =
    universeDiffs.find((d) => d.path === selectedDiffPath) ||
    universeDiffs[0] ||
    null;

  return (
    <div className="flex h-full flex-col overflow-hidden">
      {/* 事故胶囊说明与当前宇宙摘要条 */}
      {(dag.description || dag.branches[activeBranch]?.summary) && (
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-space-800/80 bg-space-950/75 px-4 py-1.5 font-mono text-[11px]">
          <div className="flex items-center gap-2 min-w-0">
            <span className="shrink-0 rounded border border-cyan-500/35 bg-cyan-950/30 px-1.5 py-0.5 text-[10px] font-bold text-signal-cyan">
              INCIDENT
            </span>
            <span className="font-bold text-slate-200 shrink-0">{dag.name}</span>
            <span className="truncate text-slate-400">— {dag.description}</span>
          </div>
          {dag.branches[activeBranch]?.summary && (
            <span className="truncate text-[10px] text-amber-300/90">
              [{activeBranch}] {dag.branches[activeBranch].summary}
            </span>
          )}
        </div>
      )}

      {/* 顶部平行宇宙轨道操作栏 */}
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-space-800 bg-space-900/80 px-4 py-2">
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-mono text-[11px] font-semibold uppercase tracking-wider text-slate-400">
            Parallel Universes:
          </span>
          {layout.lanes.map(({ branch, color }) => {
            const isActive = branch.name === activeBranch;
            const statusColor =
              branch.status === 'passed'
                ? 'text-signal-emerald border-emerald-500/40 bg-emerald-950/30'
                : branch.status === 'failed'
                  ? 'text-signal-crimson border-rose-500/40 bg-rose-950/30'
                  : 'text-signal-cyan border-cyan-500/40 bg-cyan-950/30';
            return (
              <button
                key={branch.name}
                type="button"
                onClick={() => onSelectBranch(branch.name)}
                className={`flex items-center gap-2 rounded-lg border px-2.5 py-1 font-mono text-xs transition ${
                  isActive
                    ? 'border-cyan-400/70 bg-space-800 text-white shadow-glow-cyan'
                    : 'border-space-700 bg-space-950/70 text-slate-300 hover:border-space-600'
                }`}
              >
                <span
                  className="h-2.5 w-2.5 rounded-full"
                  style={{ backgroundColor: color, boxShadow: `0 0 8px ${color}` }}
                />
                <span className="font-semibold">{branch.name}</span>
                <span
                  className={`rounded border px-1.5 py-0.2 text-[10px] uppercase ${statusColor}`}
                >
                  {branch.status}
                </span>
                {branch.mutation && (
                  <span className="rounded bg-violet-500/20 px-1.5 text-[10px] text-violet-300">
                    {branch.mutation.kind}
                  </span>
                )}
              </button>
            );
          })}
        </div>

        {/* 右侧控制组：缩放 + 双宇宙并排对比 + 一键分叉 */}
        <div className="flex items-center gap-2">
          <div className="flex items-center rounded-lg border border-space-700 bg-space-950 p-0.5 font-mono text-xs">
            <button
              type="button"
              onClick={() => setZoom((z) => Math.max(0.65, Number((z - 0.15).toFixed(2))))}
              className="rounded px-2 py-1 text-slate-300 hover:bg-space-800"
              title="Zoom Out"
            >
              <ZoomOut className="h-3.5 w-3.5" />
            </button>
            <button
              type="button"
              onClick={() => setZoom(1)}
              className="px-2 py-1 text-[11px] text-slate-300 hover:text-signal-cyan tabular-nums"
              title="Reset Zoom"
            >
              {Math.round(zoom * 100)}%
            </button>
            <button
              type="button"
              onClick={() => setZoom((z) => Math.min(1.6, Number((z + 0.15).toFixed(2))))}
              className="rounded px-2 py-1 text-slate-300 hover:bg-space-800"
              title="Zoom In"
            >
              <ZoomIn className="h-3.5 w-3.5" />
            </button>
          </div>

          <button
            type="button"
            onClick={() => setShowCompare((v) => !v)}
            className={`flex items-center gap-1.5 rounded-lg border px-3 py-1.5 font-mono text-xs font-semibold transition ${
              showCompare
                ? 'border-amber-400/60 bg-amber-500/15 text-signal-amber shadow-glow-amber'
                : 'border-space-600 bg-space-850 text-slate-200 hover:border-amber-400/50 hover:text-signal-amber'
            }`}
          >
            <Columns className="h-3.5 w-3.5" />
            <span>Universe Diff</span>
          </button>

          <button
            type="button"
            onClick={() => openForkDrawer(selectedNode)}
            className="flex items-center gap-1.5 rounded-lg border border-cyan-400/60 bg-cyan-500/20 px-3 py-1.5 font-mono text-xs font-bold text-signal-cyan shadow-glow-cyan transition hover:bg-cyan-500/30"
          >
            <GitFork className="h-3.5 w-3.5" />
            <span>Fork Universe</span>
          </button>
        </div>
      </div>

      {/* 主体区域：左侧交互式 SVG DAG 画布 + 右侧选中节点详情与快捷 Fork 面板 */}
      <div className="flex min-h-0 flex-1 flex-col lg:flex-row overflow-hidden">
        {/* SVG 平行宇宙拓扑画布 */}
        <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
          <div className="relative flex-1 overflow-auto bg-blueprint-grid">
            <svg
              width={layout.width * zoom}
              height={layout.height * zoom}
              viewBox={`0 0 ${layout.width} ${layout.height}`}
              className="select-none"
            >
              <defs>
                <filter id="nodeGlowCyan" x="-50%" y="-50%" width="200%" height="200%">
                  <feGaussianBlur stdDeviation="4" result="blur" />
                  <feMerge>
                    <feMergeNode in="blur" />
                    <feMergeNode in="SourceGraphic" />
                  </feMerge>
                </filter>
                <linearGradient id="forkEdgeGrad" x1="0%" y1="0%" x2="100%" y2="100%">
                  <stop offset="0%" stopColor="#00E5FF" stopOpacity="0.9" />
                  <stop offset="100%" stopColor="#FFB020" stopOpacity="0.95" />
                </linearGradient>
              </defs>

              {/* 平行宇宙泳道导轨与左侧分支铭牌 */}
              {layout.lanes.map(({ branch, y, color, exclusiveCount }) => {
                const isSelectedLane = branch.name === activeBranch;
                return (
                  <g key={`lane-${branch.name}`}>
                    <rect
                      x={12}
                      y={y - 34}
                      width={layout.width - 24}
                      height={68}
                      rx={10}
                      fill={
                        isSelectedLane
                          ? 'rgba(0, 229, 255, 0.045)'
                          : 'rgba(15, 19, 28, 0.35)'
                      }
                      stroke={
                        isSelectedLane
                          ? 'rgba(0, 229, 255, 0.25)'
                          : 'rgba(30, 38, 56, 0.55)'
                      }
                      strokeWidth={1}
                    />
                    <line
                      x1={210}
                      y1={y}
                      x2={layout.width - 28}
                      y2={y}
                      stroke={color}
                      strokeOpacity={isSelectedLane ? 0.28 : 0.14}
                      strokeDasharray="5 5"
                      strokeWidth={1.5}
                    />
                    {/* 轨道左侧铭牌 */}
                    <g
                      className="cursor-pointer"
                      onClick={() => onSelectBranch(branch.name)}
                    >
                      <rect
                        x={20}
                        y={y - 22}
                        width={186}
                        height={44}
                        rx={8}
                        fill="#0F131C"
                        stroke={isSelectedLane ? color : '#2A354D'}
                        strokeWidth={isSelectedLane ? 1.6 : 1}
                      />
                      <circle cx={34} cy={y - 6} r={4.5} fill={color} />
                      <text
                        x={45}
                        y={y - 2}
                        fill="#F1F5F9"
                        fontSize="11"
                        fontWeight="700"
                        fontFamily="JetBrains Mono, monospace"
                      >
                        {branch.name.length > 21
                          ? `${branch.name.slice(0, 20)}…`
                          : branch.name}
                      </text>
                      <text
                        x={30}
                        y={y + 13}
                        fill={
                          branch.status === 'passed'
                            ? '#10B981'
                            : branch.status === 'failed'
                              ? '#FF4D6A'
                              : '#94A3B8'
                        }
                        fontSize="9.5"
                        fontFamily="JetBrains Mono, monospace"
                      >
                        {branch.status.toUpperCase()} • {exclusiveCount} nodes
                      </text>
                    </g>
                  </g>
                );
              })}

              {/* 因果连线与反事实分叉贝塞尔曲线 */}
              {layout.edges.map((edge) => {
                const dx = Math.max(36, (edge.x2 - edge.x1) * 0.55);
                const d = edge.isForkEdge
                  ? `M ${edge.x1} ${edge.y1} C ${edge.x1 + dx} ${edge.y1}, ${edge.x2 - dx} ${edge.y2}, ${edge.x2} ${edge.y2}`
                  : `M ${edge.x1} ${edge.y1} L ${edge.x2} ${edge.y2}`;
                const onActiveChain =
                  activeTimelineIds.has(edge.fromId) &&
                  activeTimelineIds.has(edge.toId);

                return (
                  <g key={edge.id}>
                    <path
                      d={d}
                      fill="none"
                      stroke={edge.isForkEdge ? 'url(#forkEdgeGrad)' : edge.color}
                      strokeWidth={onActiveChain ? 3 : edge.isForkEdge ? 2.4 : 1.7}
                      strokeOpacity={onActiveChain ? 0.95 : 0.45}
                      strokeDasharray={edge.isForkEdge ? '6 3' : undefined}
                    />
                  </g>
                );
              })}

              {/* DAG 执行状态节点 */}
              {layout.nodes.map((ln) => {
                const { node } = ln;
                const isSelected = node.id === selectedNodeId;
                const onActiveTimeline = activeTimelineIds.has(node.id);
                const kindMeta = getNodeKindMeta(node.kind);
                const hasBust = bustNodeIds.has(node.id);
                const hasMutation = Boolean(node.mutation);
                const assertionFailed =
                  node.assertion && !node.assertion.passed;
                const assertionPassed =
                  node.assertion && node.assertion.passed;

                const ringColor = assertionFailed
                  ? '#FF4D6A'
                  : assertionPassed
                    ? '#10B981'
                    : isSelected
                      ? '#00E5FF'
                      : kindMeta.color;

                return (
                  <g
                    key={node.id}
                    transform={`translate(${ln.x}, ${ln.y})`}
                    onClick={() => onSelectNode(node)}
                    className="cursor-pointer"
                    opacity={onActiveTimeline || isSelected ? 1 : 0.68}
                  >
                    {/* 选中态发光脉冲外环 */}
                    {isSelected && (
                      <circle
                        r={23}
                        fill="none"
                        stroke="#00E5FF"
                        strokeWidth={2}
                        strokeOpacity={0.75}
                        strokeDasharray="4 3"
                        filter="url(#nodeGlowCyan)"
                      />
                    )}

                    {/* 断言失败/通过高亮光晕 */}
                    {(assertionFailed || assertionPassed) && (
                      <circle
                        r={19}
                        fill={
                          assertionFailed
                            ? 'rgba(255, 77, 106, 0.2)'
                            : 'rgba(16, 185, 129, 0.2)'
                        }
                      />
                    )}

                    {/* 节点核心圆盘 */}
                    <circle
                      r={14.5}
                      fill="#0B0E14"
                      stroke={ringColor}
                      strokeWidth={isSelected ? 2.8 : 2}
                    />
                    <circle
                      r={11}
                      fill={kindMeta.bg}
                    />

                    {/* 节点类别简写 */}
                    <text
                      textAnchor="middle"
                      dy="3.5"
                      fill={ringColor}
                      fontSize="8.5"
                      fontWeight="700"
                      fontFamily="JetBrains Mono, monospace"
                    >
                      {kindMeta.short}
                    </text>

                    {/* 步号角标 */}
                    <rect
                      x={-17}
                      y={-27}
                      width={34}
                      height={12}
                      rx={3}
                      fill="#131824"
                      stroke="#2A354D"
                      strokeWidth={0.8}
                    />
                    <text
                      x={0}
                      y={-18.5}
                      textAnchor="middle"
                      fill="#CBD5E1"
                      fontSize="8"
                      fontFamily="JetBrains Mono, monospace"
                    >
                      #{String(node.step).padStart(2, '0')}
                    </text>

                    {/* KV-Cache 击穿闪电告警角标 */}
                    {hasBust && (
                      <g transform="translate(12, -13)">
                        <circle r={6.5} fill="#FF4D6A" stroke="#0B0E14" strokeWidth={1.2} />
                        <text
                          textAnchor="middle"
                          dy="3"
                          fill="#FFFFFF"
                          fontSize="8.5"
                          fontWeight="800"
                        >
                          ⚡
                        </text>
                      </g>
                    )}

                    {/* 反事实变异徽章 */}
                    {hasMutation && (
                      <g transform="translate(-12, -13)">
                        <circle r={6.5} fill="#A855F7" stroke="#0B0E14" strokeWidth={1.2} />
                        <text
                          textAnchor="middle"
                          dy="3"
                          fill="#FFFFFF"
                          fontSize="8"
                          fontWeight="800"
                        >
                          M
                        </text>
                      </g>
                    )}

                    {/* 节点底部精简标签 */}
                    <text
                      y={27}
                      textAnchor="middle"
                      fill={isSelected ? '#00E5FF' : '#94A3B8'}
                      fontSize="9"
                      fontFamily="JetBrains Mono, monospace"
                    >
                      {node.label.length > 13
                        ? `${node.label.slice(0, 12)}…`
                        : node.label}
                    </text>
                  </g>
                );
              })}
            </svg>

            {/* 左下角图例条 */}
            <div className="sticky bottom-3 left-3 inline-flex flex-wrap items-center gap-3 rounded-lg border border-space-700 bg-space-950/90 px-3 py-1.5 font-mono text-[10px] text-slate-300 backdrop-blur">
              <span className="flex items-center gap-1">
                <span className="h-2 w-2 rounded-full bg-signal-cyan" /> REQ/RES LLM
              </span>
              <span className="flex items-center gap-1">
                <span className="h-2 w-2 rounded-full bg-signal-amber" /> MCP Tool
              </span>
              <span className="flex items-center gap-1">
                <span className="h-2 w-2 rounded-full bg-signal-emerald" /> Merkle FS
              </span>
              <span className="flex items-center gap-1">
                <span className="h-2 w-2 rounded-full bg-signal-crimson" /> ⚡ KV Bust / Fail
              </span>
              <span className="flex items-center gap-1">
                <span className="h-2 w-2 rounded-full bg-violet-400" /> M Counterfactual Fork
              </span>
            </div>
          </div>

          {/* 底部可展开：双宇宙并排 Diff 对比面板 */}
          {showCompare && comparison && (
            <div className="h-[46%] shrink-0 overflow-auto border-t border-amber-500/30 bg-space-950/95 p-4">
              <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-2 font-mono text-xs">
                  <Columns className="h-4 w-4 text-signal-amber" />
                  <span className="font-bold text-slate-100">
                    DUAL-UNIVERSE SIDE-BY-SIDE DIFF
                  </span>
                  <select
                    aria-label="Universe A"
                    value={compareBranchA}
                    onChange={(e) => setCompareBranchA(e.target.value)}
                    className="rounded border border-space-700 bg-space-900 px-2 py-1 text-xs text-signal-cyan"
                  >
                    {orderedBranches.map((b) => (
                      <option key={b.name} value={b.name}>
                        Universe A: {b.name} ({b.status})
                      </option>
                    ))}
                  </select>
                  <span className="text-slate-500">vs</span>
                  <select
                    aria-label="Universe B"
                    value={compareBranchB}
                    onChange={(e) => setCompareBranchB(e.target.value)}
                    className="rounded border border-space-700 bg-space-900 px-2 py-1 text-xs text-signal-emerald"
                  >
                    {orderedBranches.map((b) => (
                      <option key={b.name} value={b.name}>
                        Universe B: {b.name} ({b.status})
                      </option>
                    ))}
                  </select>
                  {comparison.lcaNode && (
                    <span className="rounded border border-space-700 bg-space-900 px-2 py-0.5 text-[11px] text-slate-300">
                      LCA Divergence: Step #{comparison.lcaNode.step} (
                      {comparison.lcaNode.id}) • {comparison.sharedSteps} shared steps
                    </span>
                  )}
                </div>
                <button
                  type="button"
                  onClick={() => setShowCompare(false)}
                  className="rounded p-1 text-slate-400 hover:bg-space-800 hover:text-white"
                >
                  <X className="h-4 w-4" />
                </button>
              </div>

              <div className="grid grid-cols-1 xl:grid-cols-12 gap-3">
                {/* 左栏：两平行宇宙指标与分叉后独立轨迹并排对比 */}
                <div className="xl:col-span-5 grid grid-cols-2 gap-2 font-mono text-xs">
                  {/* Universe A 卡片 */}
                  <div className="rounded-lg border border-cyan-500/30 bg-space-900/80 p-3">
                    <div className="flex items-center justify-between border-b border-space-800 pb-1.5">
                      <span className="font-bold text-signal-cyan">
                        {comparison.branchA}
                      </span>
                      <span className="text-[10px] uppercase text-slate-400">
                        {dag.branches[comparison.branchA]?.status}
                      </span>
                    </div>
                    <div className="mt-2 space-y-1 text-[11px] tabular-nums text-slate-300">
                      <div>Steps: {comparison.metricsA.steps} ({comparison.onlyA.length} diverged)</div>
                      <div>Tokens: {formatTokens(comparison.metricsA.inputTokens + comparison.metricsA.outputTokens)}</div>
                      <div>Cost: {formatUSD(comparison.metricsA.costUSD)}</div>
                      <div>Latency: {comparison.metricsA.latencyMs}ms</div>
                    </div>
                    <div className="mt-2 max-h-28 overflow-auto space-y-1 border-t border-space-800 pt-2">
                      {comparison.onlyA.length === 0 ? (
                        <div className="text-[10px] text-slate-500">No exclusive steps</div>
                      ) : (
                        comparison.onlyA.map((n) => (
                          <div
                            key={n.id}
                            onClick={() => onSelectNode(n)}
                            className="cursor-pointer truncate rounded bg-space-950 px-2 py-1 text-[10px] text-slate-300 hover:text-signal-cyan"
                          >
                            #{n.step} [{n.kind}] {n.label}
                          </div>
                        ))
                      )}
                    </div>
                  </div>

                  {/* Universe B 卡片 */}
                  <div className="rounded-lg border border-emerald-500/30 bg-space-900/80 p-3">
                    <div className="flex items-center justify-between border-b border-space-800 pb-1.5">
                      <span className="font-bold text-signal-emerald">
                        {comparison.branchB}
                      </span>
                      <span className="text-[10px] uppercase text-slate-400">
                        {dag.branches[comparison.branchB]?.status}
                      </span>
                    </div>
                    <div className="mt-2 space-y-1 text-[11px] tabular-nums text-slate-300">
                      <div>Steps: {comparison.metricsB.steps} ({comparison.onlyB.length} diverged)</div>
                      <div>Tokens: {formatTokens(comparison.metricsB.inputTokens + comparison.metricsB.outputTokens)}</div>
                      <div>Cost: {formatUSD(comparison.metricsB.costUSD)}</div>
                      <div>Latency: {comparison.metricsB.latencyMs}ms</div>
                    </div>
                    <div className="mt-2 max-h-28 overflow-auto space-y-1 border-t border-space-800 pt-2">
                      {comparison.onlyB.length === 0 ? (
                        <div className="text-[10px] text-slate-500">No exclusive steps</div>
                      ) : (
                        comparison.onlyB.map((n) => (
                          <div
                            key={n.id}
                            onClick={() => onSelectNode(n)}
                            className="cursor-pointer truncate rounded bg-space-950 px-2 py-1 text-[10px] text-slate-300 hover:text-signal-emerald"
                          >
                            #{n.step} [{n.kind}] {n.label}
                          </div>
                        ))
                      )}
                    </div>
                  </div>
                </div>

                {/* 右栏：两平行宇宙 Head 快照的真实 WASM Merkle FS Diff */}
                <div className="xl:col-span-7 rounded-lg border border-space-750 bg-space-900/70 p-3">
                  <div className="mb-2 flex flex-wrap items-center justify-between gap-2 font-mono text-xs">
                    <span className="font-semibold text-slate-200">
                      WASM Merkle Workspace Delta ({comparison.branchA} → {comparison.branchB})
                    </span>
                    <div className="flex flex-wrap gap-1">
                      {universeDiffs.map((f) => (
                        <button
                          key={f.path}
                          type="button"
                          onClick={() => setSelectedDiffPath(f.path)}
                          className={`rounded px-2 py-0.5 text-[11px] ${
                            activeDiffEntry?.path === f.path
                              ? 'bg-cyan-500/20 text-signal-cyan border border-cyan-500/40'
                              : 'bg-space-950 text-slate-400 hover:text-slate-200'
                          }`}
                        >
                          {f.path} (+{f.linesAdded}/-{f.linesRemoved})
                        </button>
                      ))}
                    </div>
                  </div>
                  {diffLoading ? (
                    <div className="py-6 text-center font-mono text-xs text-slate-400">
                      Computing Merkle tree delta in WASM...
                    </div>
                  ) : activeDiffEntry ? (
                    <UnifiedDiffBlock
                      unifiedDiff={activeDiffEntry.unifiedDiff}
                      maxHeightClass="max-h-44"
                    />
                  ) : (
                    <div className="rounded border border-space-800 bg-space-950/60 py-6 text-center font-mono text-xs text-slate-500">
                      Identical Merkle filesystem state between selected universe heads.
                    </div>
                  )}
                </div>
              </div>
            </div>
          )}
        </div>

        {/* 右侧：当前选中节点状态遥测 & 一键反事实分叉面板 */}
        <aside className="w-full lg:w-80 xl:w-96 shrink-0 overflow-y-auto border-t lg:border-t-0 lg:border-l border-space-800 bg-space-900/90 p-4 font-mono">
          {selectedNode ? (
            <div className="space-y-4">
              <div className="flex items-start justify-between gap-2">
                <div>
                  <div className="flex items-center gap-2">
                    <span className="rounded bg-cyan-500/15 px-2 py-0.5 text-[11px] font-bold text-signal-cyan">
                      STEP #{selectedNode.step}
                    </span>
                    <span className="text-xs text-slate-400">
                      {selectedNode.id}
                    </span>
                  </div>
                  <h3 className="mt-1.5 text-sm font-bold text-slate-100">
                    {selectedNode.label}
                  </h3>
                </div>
                <span className="rounded border border-space-700 bg-space-950 px-2 py-0.5 text-[10px] uppercase text-slate-300">
                  {selectedNode.kind}
                </span>
              </div>

              {/* 关键哈希与分支元数据 */}
              <div className="grid grid-cols-2 gap-2 rounded-lg border border-space-750 bg-space-950/80 p-2.5 text-[11px]">
                <div>
                  <div className="text-slate-500">Universe</div>
                  <div className="font-semibold text-signal-cyan">
                    {selectedNode.branch}
                  </div>
                </div>
                <div>
                  <div className="text-slate-500">Merkle FS Root</div>
                  <div className="font-semibold text-emerald-300">
                    {shortHash(selectedNode.fsTreeHash, 12)}
                  </div>
                </div>
                {selectedNode.llm && (
                  <>
                    <div>
                      <div className="text-slate-500">Model</div>
                      <div className="truncate text-slate-200">
                        {selectedNode.llm.model}
                      </div>
                    </div>
                    <div>
                      <div className="text-slate-500">Tokens / Cost</div>
                      <div className="text-slate-200 tabular-nums">
                        {formatTokens(
                          selectedNode.llm.inputTokens +
                            selectedNode.llm.outputTokens
                        )}{' '}
                        • {formatUSD(selectedNode.llm.costUSD)}
                      </div>
                    </div>
                  </>
                )}
                {selectedNode.mcp && (
                  <>
                    <div>
                      <div className="text-slate-500">MCP Tool</div>
                      <div className="text-signal-amber">
                        {selectedNode.mcp.toolName || selectedNode.mcp.method}
                      </div>
                    </div>
                    <div>
                      <div className="text-slate-500">RPC Latency</div>
                      <div className="text-slate-200">
                        {selectedNode.mcp.durationMs} ms
                      </div>
                    </div>
                  </>
                )}
              </div>

              {/* 反事实变异详情（若该节点含变异） */}
              {selectedNode.mutation && (
                <div className="rounded-lg border border-violet-500/40 bg-violet-950/20 p-3 text-xs">
                  <div className="flex items-center gap-1.5 font-bold text-violet-300">
                    <Sparkles className="h-3.5 w-3.5" />
                    <span>Counterfactual Mutation: {selectedNode.mutation.kind}</span>
                  </div>
                  <div className="mt-1 text-[11px] text-slate-300">
                    Target: <span className="text-white">{selectedNode.mutation.target}</span>
                  </div>
                  {selectedNode.mutation.note && (
                    <div className="mt-1 text-[11px] text-slate-400">
                      {selectedNode.mutation.note}
                    </div>
                  )}
                </div>
              )}

              {/* 断言状态卡片 */}
              {selectedNode.assertion && (
                <div
                  className={`rounded-lg border p-3 text-xs ${
                    selectedNode.assertion.passed
                      ? 'border-emerald-500/40 bg-emerald-950/25 text-emerald-200'
                      : 'border-rose-500/40 bg-rose-950/25 text-rose-200'
                  }`}
                >
                  <div className="flex items-center gap-1.5 font-bold">
                    {selectedNode.assertion.passed ? (
                      <CheckCircle2 className="h-4 w-4 text-signal-emerald" />
                    ) : (
                      <AlertTriangle className="h-4 w-4 text-signal-crimson" />
                    )}
                    <span>
                      Assertion {selectedNode.assertion.passed ? 'PASSED' : 'FAILED'} (exit{' '}
                      {selectedNode.assertion.exitCode})
                    </span>
                  </div>
                  <div className="mt-1 text-[11px] opacity-85">
                    $ {selectedNode.assertion.command}
                  </div>
                  <pre className="mt-2 max-h-28 overflow-auto whitespace-pre-wrap rounded bg-space-950/80 p-2 text-[10px]">
                    {selectedNode.assertion.output}
                  </pre>
                </div>
              )}

              {/* KV 击穿提示 */}
              {bustNodeIds.has(selectedNode.id) && (
                <div className="flex items-center gap-2 rounded-lg border border-rose-500/40 bg-rose-950/20 px-3 py-2 text-xs text-rose-200">
                  <Zap className="h-4 w-4 shrink-0 text-signal-crimson" />
                  <span>
                    KV-Cache Prefix Bust detected at this node! Switch to KV X-Ray for byte-offset microscope.
                  </span>
                </div>
              )}

              {/* 一键启动 3 种反事实分叉快捷动作 */}
              <div className="space-y-2 rounded-lg border border-space-750 bg-space-950/60 p-3">
                <div className="flex items-center gap-1.5 text-xs font-bold text-slate-200">
                  <GitFork className="h-3.5 w-3.5 text-signal-cyan" />
                  <span>Counterfactual Fork from Step #{selectedNode.step}</span>
                </div>
                <p className="text-[11px] text-slate-400">
                  Spawn a new deterministic universe in WASM with an intervention applied at this state:
                </p>
                <div className="grid grid-cols-1 gap-1.5 pt-1">
                  <button
                    type="button"
                    onClick={() => openForkDrawer(selectedNode, 'prompt_edit')}
                    className="flex items-center justify-between rounded border border-cyan-500/35 bg-cyan-950/25 px-2.5 py-1.5 text-left text-xs text-cyan-200 transition hover:bg-cyan-500/20"
                  >
                    <span>+ Fork with Prompt Edit</span>
                    <span className="text-[10px] opacity-75">prompt_edit</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => openForkDrawer(selectedNode, 'tool_override')}
                    className="flex items-center justify-between rounded border border-amber-500/35 bg-amber-950/25 px-2.5 py-1.5 text-left text-xs text-amber-200 transition hover:bg-amber-500/20"
                  >
                    <span>+ Fork with MCP Tool Override</span>
                    <span className="text-[10px] opacity-75">tool_override</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => openForkDrawer(selectedNode, 'context_compile')}
                    className="flex items-center justify-between rounded border border-emerald-500/35 bg-emerald-950/25 px-2.5 py-1.5 text-left text-xs text-emerald-200 transition hover:bg-emerald-500/20"
                  >
                    <span>+ Fork with ContextCC (-O3)</span>
                    <span className="text-[10px] opacity-75">context_compile</span>
                  </button>
                </div>
              </div>

              <button
                type="button"
                onClick={onInspectInTimeTravel}
                className="flex w-full items-center justify-center gap-2 rounded-lg border border-space-600 bg-space-800 px-3 py-2 text-xs font-semibold text-slate-100 transition hover:border-cyan-400/60 hover:text-signal-cyan"
              >
                <LocateFixed className="h-3.5 w-3.5" />
                <span>Inspect Payload &amp; Merkle FS Diff →</span>
              </button>
            </div>
          ) : (
            <div className="py-12 text-center text-xs text-slate-500">
              Select any node in the Multiverse DAG to inspect state or fork a parallel universe.
            </div>
          )}
        </aside>
      </div>

      {/* 反事实 Fork 模态框 */}
      {forkModalOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 p-4 backdrop-blur-sm">
          <form
            onSubmit={handleConfirmFork}
            className="w-full max-w-xl rounded-xl border border-cyan-500/40 bg-space-900 p-5 font-mono shadow-glow-cyan"
          >
            <div className="flex items-center justify-between border-b border-space-800 pb-3">
              <div className="flex items-center gap-2">
                <GitBranch className="h-4 w-4 text-signal-cyan" />
                <h3 className="text-sm font-bold text-white">
                  FORK NEW COUNTERFACTUAL UNIVERSE (WASM)
                </h3>
              </div>
              <button
                type="button"
                onClick={() => setForkModalOpen(false)}
                className="rounded p-1 text-slate-400 hover:bg-space-800 hover:text-white"
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            <div className="mt-4 space-y-3 text-xs">
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div>
                  <label className="block text-[11px] text-slate-400">
                    Fork From Node
                  </label>
                  <select
                    value={forkFromId}
                    onChange={(e) => {
                      const nid = e.target.value;
                      setForkFromId(nid);
                      if (dag.nodes[nid]) {
                        populateMutationDefaults(dag.nodes[nid], mutationKind);
                      }
                    }}
                    className="mt-1 w-full rounded-lg border border-space-700 bg-space-950 px-2.5 py-1.5 text-slate-100"
                  >
                    {Object.values(dag.nodes)
                      .sort((a, b) => a.step - b.step)
                      .map((n) => (
                        <option key={n.id} value={n.id}>
                          #{n.step} [{n.branch}] {n.label} ({n.id})
                        </option>
                      ))}
                  </select>
                </div>

                <div>
                  <label className="block text-[11px] text-slate-400">
                    New Universe Name
                  </label>
                  <input
                    type="text"
                    value={newBranchName}
                    onChange={(e) => setNewBranchName(e.target.value)}
                    placeholder="e.g. fix-jwt-pin-config"
                    className="mt-1 w-full rounded-lg border border-space-700 bg-space-950 px-2.5 py-1.5 text-signal-cyan focus:border-cyan-400 focus:outline-none"
                  />
                </div>
              </div>

              {/* 3 种变异类型切换 */}
              <div>
                <label className="block text-[11px] text-slate-400">
                  Intervention Mutation Type
                </label>
                <div className="mt-1 grid grid-cols-3 gap-2">
                  {(
                    [
                      { id: 'prompt_edit', label: 'prompt_edit' },
                      { id: 'tool_override', label: 'tool_override' },
                      { id: 'context_compile', label: 'context_compile' },
                    ] as Array<{ id: MutationKind; label: string }>
                  ).map((mk) => (
                    <button
                      key={mk.id}
                      type="button"
                      onClick={() => {
                        setMutationKind(mk.id);
                        if (dag.nodes[forkFromId]) {
                          populateMutationDefaults(dag.nodes[forkFromId], mk.id);
                        }
                      }}
                      className={`rounded-lg border px-2.5 py-1.5 text-xs font-semibold transition ${
                        mutationKind === mk.id
                          ? 'border-cyan-400 bg-cyan-500/20 text-signal-cyan'
                          : 'border-space-700 bg-space-950 text-slate-400 hover:text-slate-200'
                      }`}
                    >
                      {mk.label}
                    </button>
                  ))}
                </div>
              </div>

              <div>
                <label className="block text-[11px] text-slate-400">
                  Target Section / Tool / Compiler Level
                </label>
                <input
                  type="text"
                  value={mutationTarget}
                  onChange={(e) => setMutationTarget(e.target.value)}
                  className="mt-1 w-full rounded-lg border border-space-700 bg-space-950 px-2.5 py-1.5 text-slate-100"
                />
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div>
                  <label className="block text-[11px] text-rose-300">
                    Before (Original State)
                  </label>
                  <textarea
                    rows={4}
                    value={mutationBefore}
                    onChange={(e) => setMutationBefore(e.target.value)}
                    className="mt-1 w-full rounded-lg border border-space-700 bg-space-950 p-2 text-[11px] text-slate-300"
                  />
                </div>
                <div>
                  <label className="block text-[11px] text-emerald-300">
                    After (Counterfactual Intervention)
                  </label>
                  <textarea
                    rows={4}
                    value={mutationAfter}
                    onChange={(e) => setMutationAfter(e.target.value)}
                    className="mt-1 w-full rounded-lg border border-emerald-500/40 bg-space-950 p-2 text-[11px] text-emerald-200 focus:border-emerald-400 focus:outline-none"
                  />
                </div>
              </div>

              <div>
                <label className="block text-[11px] text-slate-400">
                  Engineering Hypothesis Note
                </label>
                <input
                  type="text"
                  value={mutationNote}
                  onChange={(e) => setMutationNote(e.target.value)}
                  className="mt-1 w-full rounded-lg border border-space-700 bg-space-950 px-2.5 py-1.5 text-slate-200"
                />
              </div>

              {forkError && (
                <div className="rounded-lg border border-rose-500/50 bg-rose-950/40 px-3 py-2 text-rose-200">
                  {forkError}
                </div>
              )}
            </div>

            <div className="mt-5 flex items-center justify-end gap-2 border-t border-space-800 pt-3">
              <button
                type="button"
                onClick={() => setForkModalOpen(false)}
                className="rounded-lg border border-space-700 bg-space-950 px-3 py-1.5 text-xs text-slate-300 hover:bg-space-800"
              >
                Cancel
              </button>
              <button
                type="submit"
                disabled={forkBusy}
                className="flex items-center gap-1.5 rounded-lg border border-cyan-400/60 bg-cyan-500/25 px-4 py-1.5 text-xs font-bold text-signal-cyan shadow-glow-cyan hover:bg-cyan-500/35 disabled:opacity-50"
              >
                {forkBusy ? (
                  <Play className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <Plus className="h-3.5 w-3.5" />
                )}
                <span>Execute WASM Fork</span>
              </button>
            </div>
          </form>
        </div>
      )}
    </div>
  );
};
