// ChronoDAG Studio 根控制台容器
// 统一编排 Go WASM 内核生命周期、内置/离线拖拽 .atrace 胶囊加载、4 大核心工程视图与底部高精度时光滑块联动

import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { AlertTriangle, Cpu, RefreshCw, Upload } from 'lucide-react';
import type {
  BackendPolicy,
  CapsuleSummary,
  CausalBisectResult,
  ContextCompileResult,
  DAGTopology,
  ExecutionNode,
  KVCacheAnalysis,
  MutationSpec,
  OptLevel,
  StudioViewId,
} from './types/chronodag';
import { BUILTIN_CAPSULES, wasmBridge } from './bridge/wasmBridge';
import { getBranchTimeline, getOrderedBranches } from './utils/dagUtils';
import { TopCommandBar } from './components/TopCommandBar';
import { MultiverseGraph } from './components/MultiverseGraph';
import { TimeTravelInspector } from './components/TimeTravelInspector';
import { TimelineScrubberBar } from './components/TimelineScrubberBar';
import { KVCacheXRayView } from './components/KVCacheXRayView';
import { CausalBisectLab } from './components/CausalBisectLab';
import { PluginInstallModal } from './components/PluginInstallModal';

export const App: React.FC = () => {
  // 顶层选择器 Key（内置 slug 或本地上传 capsule.id）-> 真实 WASM 内核 capsule.id 映射
  const [selectorKey, setSelectorKey] = useState<string>(
    BUILTIN_CAPSULES[0].slug
  );
  const [slugToRealId, setSlugToRealId] = useState<Record<string, string>>({});
  const [capsules, setCapsules] = useState<Record<string, CapsuleSummary>>({});

  const [activeCapsuleId, setActiveCapsuleId] = useState<string>('');
  const [dag, setDag] = useState<DAGTopology | null>(null);
  const [activeBranch, setActiveBranch] = useState<string>('main');
  const [timelineIndex, setTimelineIndex] = useState<number>(0);

  const [backend, setBackend] = useState<BackendPolicy>('anthropic');
  const [optLevel, setOptLevel] = useState<OptLevel>('O2');
  const [activeView, setActiveView] = useState<StudioViewId>('multiverse');

  // WASM 实时计算分析态
  const [kvAnalysis, setKvAnalysis] = useState<KVCacheAnalysis | null>(null);
  const [o3Preview, setO3Preview] = useState<ContextCompileResult | null>(null);
  const [compileResult, setCompileResult] =
    useState<ContextCompileResult | null>(null);
  const [bisectBranch, setBisectBranch] = useState<string>('');
  const [bisectResult, setBisectResult] = useState<CausalBisectResult | null>(
    null
  );
  const [bisectNotice, setBisectNotice] = useState<string>('');

  // 加载/错误/播放/拖拽交互状态
  const [isLoading, setIsLoading] = useState<boolean>(true);
  const [isCompiling, setIsCompiling] = useState<boolean>(false);
  const [isBisecting, setIsBisecting] = useState<boolean>(false);
  const [bootError, setBootError] = useState<string>('');
  const [wasmLatencyMs, setWasmLatencyMs] = useState<number>(0);
  const [wasmSizeKB, setWasmSizeKB] = useState<number>(0);

  const [isPlaying, setIsPlaying] = useState<boolean>(false);
  const [playbackMs, setPlaybackMs] = useState<number>(900);
  const [isDraggingFile, setIsDraggingFile] = useState<boolean>(false);
  const [pluginModalOpen, setPluginModalOpen] = useState<boolean>(false);

  const syncTelemetry = useCallback(() => {
    setWasmLatencyMs(wasmBridge.lastCallLatencyMs);
    setWasmSizeKB(wasmBridge.wasmBinarySizeKB);
  }, []);

  // 挂载并激活一颗已送入 WASM 的胶囊
  const activateCapsule = useCallback(
    async (summary: CapsuleSummary, uiKey: string) => {
      const realId = summary.id;
      setCapsules((prev) => ({ ...prev, [realId]: summary }));
      setSlugToRealId((prev) => ({ ...prev, [uiKey]: realId, [realId]: realId }));
      setSelectorKey(uiKey);
      setActiveCapsuleId(realId);

      const loadedDag = await wasmBridge.getDAG(realId);
      syncTelemetry();
      setDag(loadedDag);

      const defBranch =
        loadedDag.defaultBranch ||
        Object.keys(loadedDag.branches)[0] ||
        'main';
      setActiveBranch(defBranch);

      const line = getBranchTimeline(loadedDag, defBranch);
      setTimelineIndex(Math.max(0, line.length - 1));
      setIsPlaying(false);

      // 自动挑选首个失败分支用于 Causal Bisect
      const branches = getOrderedBranches(loadedDag);
      const failed = branches.find((b) => b.status === 'failed');
      setBisectBranch(failed ? failed.name : defBranch);
    },
    [syncTelemetry]
  );

  // 按内置 slug 或已缓存 ID 切换胶囊
  const handleSelectCapsule = useCallback(
    async (keyOrSlug: string) => {
      setIsLoading(true);
      setBootError('');
      try {
        const cachedRealId = slugToRealId[keyOrSlug];
        if (cachedRealId && capsules[cachedRealId]) {
          await activateCapsule(capsules[cachedRealId], keyOrSlug);
          return;
        }

        const builtin = BUILTIN_CAPSULES.find((b) => b.slug === keyOrSlug);
        if (!builtin) {
          throw new Error(`Unknown capsule identifier: ${keyOrSlug}`);
        }
        const summary = await wasmBridge.fetchAndLoadCapsule(builtin.path);
        await activateCapsule(summary, builtin.slug);
      } catch (err) {
        setBootError((err as Error).message);
      } finally {
        setIsLoading(false);
      }
    },
    [activateCapsule, capsules, slugToRealId]
  );

  // 离线加载用户拖拽或选择的本地 .atrace 文件
  const handleUploadLocalFile = useCallback(
    async (file: File) => {
      setIsLoading(true);
      setBootError('');
      try {
        const summary = await wasmBridge.loadLocalFile(file);
        await activateCapsule(summary, summary.id);
      } catch (err) {
        setBootError(`Failed to parse ${file.name} via WASM: ${(err as Error).message}`);
      } finally {
        setIsLoading(false);
      }
    },
    [activateCapsule]
  );

  // 首次启动自动加载第一个内置真实事故胶囊
  useEffect(() => {
    void handleSelectCapsule(BUILTIN_CAPSULES[0].slug);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // 当前分支的有序时间轴节点链
  const timeline = useMemo(
    () => getBranchTimeline(dag, activeBranch),
    [dag, activeBranch]
  );

  useEffect(() => {
    if (timeline.length > 0 && timelineIndex >= timeline.length) {
      setTimelineIndex(timeline.length - 1);
    }
  }, [timeline.length, timelineIndex]);

  const selectedNode: ExecutionNode | null =
    timeline[Math.min(Math.max(0, timelineIndex), Math.max(0, timeline.length - 1))] ||
    null;

  // 当 activeCapsuleId / activeBranch / backend 变化时，实时调用 WASM 重算 KV-Cache 与 O3 省钱潜力
  useEffect(() => {
    if (!activeCapsuleId || !dag || !dag.branches[activeBranch]) return;
    let cancelled = false;

    (async () => {
      try {
        const [kv, o3] = await Promise.all([
          wasmBridge.analyzeKVCache(activeCapsuleId, activeBranch, backend),
          wasmBridge.compileContext(
            activeCapsuleId,
            activeBranch,
            'O3',
            backend
          ),
        ]);
        if (cancelled) return;
        setKvAnalysis(kv);
        setO3Preview(o3);
        syncTelemetry();
      } catch (err) {
        if (!cancelled) {
          console.error('WASM KV/O3 analysis error:', err);
        }
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [activeCapsuleId, dag, activeBranch, backend, syncTelemetry]);

  // 当 optLevel / activeBranch / backend 变化时，实时调用 WASM compileContext 重算当前优化等级
  useEffect(() => {
    if (!activeCapsuleId || !dag || !dag.branches[activeBranch]) return;
    let cancelled = false;
    setIsCompiling(true);

    wasmBridge
      .compileContext(activeCapsuleId, activeBranch, optLevel, backend)
      .then((res) => {
        if (cancelled) return;
        setCompileResult(res);
        syncTelemetry();
      })
      .catch((err) => {
        if (!cancelled) console.error('WASM compileContext error:', err);
      })
      .finally(() => {
        if (!cancelled) setIsCompiling(false);
      });

    return () => {
      cancelled = true;
    };
  }, [activeCapsuleId, dag, activeBranch, optLevel, backend, syncTelemetry]);

  // 当 bisectBranch 变化时，实时调用 WASM runCausalBisect
  const executeBisect = useCallback(
    async (target: string) => {
      if (!activeCapsuleId || !dag || !target || !dag.branches[target]) return;
      setIsBisecting(true);
      setBisectNotice('');
      try {
        const res = await wasmBridge.runCausalBisect(activeCapsuleId, target);
        setBisectResult(res);
        syncTelemetry();
      } catch (err) {
        setBisectResult(null);
        setBisectNotice((err as Error).message);
      } finally {
        setIsBisecting(false);
      }
    },
    [activeCapsuleId, dag, syncTelemetry]
  );

  useEffect(() => {
    if (bisectBranch) {
      void executeBisect(bisectBranch);
    }
  }, [bisectBranch, executeBisect]);

  // 时间轴自动播放定时器
  useEffect(() => {
    if (!isPlaying || timeline.length <= 1) return;
    const timer = window.setInterval(() => {
      setTimelineIndex((prev) => {
        if (prev >= timeline.length - 1) {
          setIsPlaying(false);
          return prev;
        }
        return prev + 1;
      });
    }, playbackMs);
    return () => window.clearInterval(timer);
  }, [isPlaying, playbackMs, timeline.length]);

  const handleTogglePlay = () => {
    if (!isPlaying && timelineIndex >= timeline.length - 1) {
      setTimelineIndex(0);
    }
    setIsPlaying((p) => !p);
  };

  // 点击任意 DAG 节点时，自动切换到其所属平行宇宙并定位到该步
  const handleSelectNode = useCallback(
    (node: ExecutionNode) => {
      if (!dag) return;
      const currentLine = getBranchTimeline(dag, activeBranch);
      const idxInCurrent = currentLine.findIndex((n) => n.id === node.id);
      if (idxInCurrent >= 0) {
        setTimelineIndex(idxInCurrent);
        return;
      }
      if (dag.branches[node.branch]) {
        setActiveBranch(node.branch);
        const targetLine = getBranchTimeline(dag, node.branch);
        const idx = targetLine.findIndex((n) => n.id === node.id);
        setTimelineIndex(idx >= 0 ? idx : Math.max(0, targetLine.length - 1));
      }
    },
    [dag, activeBranch]
  );

  const handleSelectBranch = useCallback(
    (branchName: string) => {
      if (!dag || !dag.branches[branchName]) return;
      setActiveBranch(branchName);
      const line = getBranchTimeline(dag, branchName);
      setTimelineIndex(Math.max(0, line.length - 1));
      setIsPlaying(false);
    },
    [dag]
  );

  // 执行真实 WASM forkBranch 反事实分叉
  const handleForkBranch = useCallback(
    async (
      fromNodeId: string,
      newBranchName: string,
      mutation: MutationSpec
    ) => {
      if (!activeCapsuleId) return;
      const updatedDag = await wasmBridge.forkBranch(
        activeCapsuleId,
        fromNodeId,
        newBranchName,
        mutation
      );
      syncTelemetry();
      setDag(updatedDag);
      if (updatedDag.branches[newBranchName]) {
        setActiveBranch(newBranchName);
        const newLine = getBranchTimeline(updatedDag, newBranchName);
        setTimelineIndex(Math.max(0, newLine.length - 1));
      }
    },
    [activeCapsuleId, syncTelemetry]
  );

  const handleJumpToNodeById = useCallback(
    (nodeId: string, preferredBranch?: string) => {
      if (!dag) return;
      const targetBranch =
        preferredBranch && dag.branches[preferredBranch]
          ? preferredBranch
          : dag.nodes[nodeId]?.branch || activeBranch;
      const line = getBranchTimeline(dag, targetBranch);
      const idx = line.findIndex((n) => n.id === nodeId);
      if (targetBranch !== activeBranch) {
        setActiveBranch(targetBranch);
      }
      if (idx >= 0) {
        setTimelineIndex(idx);
      }
    },
    [dag, activeBranch]
  );

  // 当前分支上存在 KV 击穿的节点集合
  const bustNodeIds = useMemo(() => {
    const set = new Set<string>();
    if (!kvAnalysis) return set;
    for (const st of kvAnalysis.steps) {
      if (st.bustEvents.length > 0 && st.nodeId) {
        set.add(st.nodeId);
      }
    }
    for (const b of kvAnalysis.allBustEvents) {
      if (b.nodeId) set.add(b.nodeId);
    }
    return set;
  }, [kvAnalysis]);

  const orderedBranches = useMemo(() => getOrderedBranches(dag), [dag]);

  return (
    <div
      className="relative flex h-screen w-screen flex-col overflow-hidden bg-console-grid text-slate-100"
      onDragOver={(e) => {
        e.preventDefault();
        if (!isDraggingFile) setIsDraggingFile(true);
      }}
      onDragLeave={(e) => {
        if (e.currentTarget === e.target) {
          setIsDraggingFile(false);
        }
      }}
      onDrop={(e) => {
        e.preventDefault();
        setIsDraggingFile(false);
        const file = e.dataTransfer.files?.[0];
        if (file) {
          void handleUploadLocalFile(file);
        }
      }}
    >
      {/* 全局拖拽 .atrace 离线导入浮层 */}
      {isDraggingFile && (
        <div className="pointer-events-none fixed inset-0 z-50 flex items-center justify-center bg-space-950/85 backdrop-blur-md">
          <div className="flex flex-col items-center gap-3 rounded-2xl border-2 border-dashed border-signal-cyan bg-space-900/90 px-12 py-10 font-mono shadow-glow-cyan">
            <Upload className="h-10 w-10 text-signal-cyan animate-bounce" />
            <div className="text-base font-bold text-white">
              DROP .ATRACE CAPSULE TO MOUNT OFFLINE IN GO WASM
            </div>
            <div className="text-xs text-slate-400">
              100% In-Browser Deterministic Merkle + KV-Cache + ContextCC Engine
            </div>
          </div>
        </div>
      )}

      {/* 顶部指挥栏 */}
      <TopCommandBar
        capsules={capsules}
        activeCapsuleId={selectorKey}
        onSelectCapsule={(key) => void handleSelectCapsule(key)}
        onUploadFile={(f) => void handleUploadLocalFile(f)}
        backend={backend}
        onSelectBackend={setBackend}
        activeView={activeView}
        onSelectView={setActiveView}
        dag={dag}
        activeBranch={activeBranch}
        kvAnalysis={kvAnalysis}
        o3Preview={o3Preview}
        wasmLatencyMs={wasmLatencyMs}
        wasmSizeKB={wasmSizeKB}
        isLoading={isLoading}
        onOpenPluginModal={() => setPluginModalOpen(true)}
      />

      {/* 主工作区 */}
      <main className="min-h-0 flex-1 overflow-hidden">
        {bootError ? (
          <div className="flex h-full items-center justify-center p-6 font-mono">
            <div className="max-w-lg rounded-xl border border-rose-500/45 bg-space-900/95 p-6 shadow-glow-crimson">
              <div className="flex items-center gap-2.5 text-signal-crimson">
                <AlertTriangle className="h-5 w-5 shrink-0" />
                <h2 className="text-sm font-bold">
                  WASM KERNEL OR .ATRACE CAPSULE LOAD ERROR
                </h2>
              </div>
              <p className="mt-3 text-xs leading-relaxed text-slate-300">
                {bootError}
              </p>
              <p className="mt-2 text-[11px] text-slate-400">
                Ensure <code className="text-signal-cyan">./wasm/chronodag.wasm</code>,{' '}
                <code className="text-signal-cyan">./wasm/wasm_exec.js</code>, and{' '}
                <code className="text-signal-cyan">./capsules/*.atrace</code> are built, or drag-and-drop a local{' '}
                <code className="text-white">.atrace</code> archive onto this window.
              </p>
              <div className="mt-4 flex items-center gap-2">
                <button
                  type="button"
                  onClick={() => void handleSelectCapsule(selectorKey)}
                  className="flex items-center gap-1.5 rounded-lg border border-cyan-400/60 bg-cyan-500/20 px-3.5 py-1.5 text-xs font-bold text-signal-cyan hover:bg-cyan-500/30"
                >
                  <RefreshCw className="h-3.5 w-3.5" />
                  <span>Retry WASM Mount</span>
                </button>
              </div>
            </div>
          </div>
        ) : !dag ? (
          <div className="flex h-full flex-col items-center justify-center gap-3 font-mono">
            <Cpu className="h-8 w-8 animate-pulse text-signal-cyan" />
            <div className="text-xs font-bold tracking-wider text-signal-cyan">
              BOOTING CHRONODAG GO/WASM KERNEL &amp; DECODING .ATRACE CAPSULE...
            </div>
          </div>
        ) : (
          <>
            {activeView === 'multiverse' && (
              <MultiverseGraph
                capsuleId={activeCapsuleId}
                dag={dag}
                activeBranch={activeBranch}
                selectedNodeId={selectedNode?.id || ''}
                bustNodeIds={bustNodeIds}
                onSelectNode={handleSelectNode}
                onSelectBranch={handleSelectBranch}
                onForkBranch={handleForkBranch}
                onInspectInTimeTravel={() => setActiveView('timetravel')}
              />
            )}

            {activeView === 'timetravel' && (
              <TimeTravelInspector
                capsuleId={activeCapsuleId}
                dag={dag}
                timeline={timeline}
                currentIndex={timelineIndex}
                onSelectIndex={setTimelineIndex}
              />
            )}

            {activeView === 'kvxray' && (
              <KVCacheXRayView
                backend={backend}
                activeBranch={activeBranch}
                kvAnalysis={kvAnalysis}
                compileResult={compileResult}
                optLevel={optLevel}
                isCompiling={isCompiling}
                onSelectOptLevel={setOptLevel}
                onJumpToNodeId={(nid) => handleJumpToNodeById(nid, activeBranch)}
              />
            )}

            {activeView === 'bisect' && (
              <CausalBisectLab
                branches={orderedBranches}
                targetBranch={bisectBranch || activeBranch}
                bisectResult={bisectResult}
                bisectNotice={bisectNotice}
                totalBranchSteps={
                  getBranchTimeline(dag, bisectBranch || activeBranch).length
                }
                isBisecting={isBisecting}
                onSelectTargetBranch={setBisectBranch}
                onRerunBisect={() =>
                  void executeBisect(bisectBranch || activeBranch)
                }
                onJumpToCulprit={(nodeId, br) => {
                  handleJumpToNodeById(nodeId, br);
                  setActiveView('timetravel');
                }}
              />
            )}
          </>
        )}
      </main>

      {/* 底部常驻高精度时光穿梭进度滑块（联动全视图） */}
      {dag && timeline.length > 0 && (
        <TimelineScrubberBar
          timeline={timeline}
          currentIndex={timelineIndex}
          isPlaying={isPlaying}
          playbackMs={playbackMs}
          bustNodeIds={bustNodeIds}
          activeBranch={activeBranch}
          onChangeIndex={(idx) => {
            setIsPlaying(false);
            setTimelineIndex(idx);
          }}
          onTogglePlay={handleTogglePlay}
          onChangeSpeed={setPlaybackMs}
        />
      )}

      {/* v0.2.0 一键部署多宿主插件与 SDK 交互弹窗 */}
      <PluginInstallModal
        open={pluginModalOpen}
        onClose={() => setPluginModalOpen(false)}
      />
    </div>
  );
};

export default App;
