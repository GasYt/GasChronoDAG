// 视图 2：TimeTravelInspector — 时光穿梭三栏联动工作台
// 左栏：LLM Prompt / Messages / Response / ToolCalls
// 中栏：MCP JSON-RPC 2.0 线级请求与结果载荷 + Assertion Gate 输出
// 右栏：WASM 实时 Merkle 磁盘文件树（支持目录层级、SHA-256 哈希、变更徽章）与行级红删绿增 Unified Code Diff

import React, { useEffect, useMemo, useState } from 'react';
import {
  CheckCircle2,
  Code2,
  Copy,
  Check,
  FileCode,
  FileMinus,
  FilePlus,
  FolderTree,
  HardDrive,
  MessageSquare,
  Terminal,
  Wrench,
} from 'lucide-react';
import type {
  DAGTopology,
  ExecutionNode,
  FSDiffEntry,
  MerkleFileEntry,
} from '../types/chronodag';
import { wasmBridge } from '../bridge/wasmBridge';
import { formatTokens, formatUSD, shortHash } from '../utils/dagUtils';
import { UnifiedDiffBlock } from './UnifiedDiffBlock';

interface TimeTravelInspectorProps {
  capsuleId: string;
  dag: DAGTopology;
  timeline: ExecutionNode[];
  currentIndex: number;
  onSelectIndex: (idx: number) => void;
}

type DiffScope = 'step' | 'cumulative' | 'snapshot';

export const TimeTravelInspector: React.FC<TimeTravelInspectorProps> = ({
  capsuleId,
  dag,
  timeline,
  currentIndex,
}) => {
  const safeIdx = Math.min(Math.max(0, currentIndex), Math.max(0, timeline.length - 1));
  const currentNode = timeline[safeIdx] || null;
  const prevNode = safeIdx > 0 ? timeline[safeIdx - 1] : null;
  const rootNode = timeline[0] || null;

  const [diffScope, setDiffScope] = useState<DiffScope>('step');
  const [stepDiffs, setStepDiffs] = useState<FSDiffEntry[]>([]);
  const [cumulativeDiffs, setCumulativeDiffs] = useState<FSDiffEntry[]>([]);
  const [snapshotDiffs, setSnapshotDiffs] = useState<FSDiffEntry[]>([]);
  const [selectedFilePath, setSelectedFilePath] = useState<string>('');
  const [fsLoading, setFsLoading] = useState<boolean>(false);
  const [copiedId, setCopiedId] = useState<string>('');

  // 若当前节点是 tool_result / fs_checkpoint 等没有直接挂载 LLM 的节点，同时支持查看同一步相邻 LLM/MCP 上下文
  const effectiveLLMContext = useMemo(() => {
    if (!currentNode) return null;
    if (currentNode.llm) return { node: currentNode, inherited: false };
    for (let i = safeIdx - 1; i >= 0; i--) {
      if (timeline[i].llm) {
        return { node: timeline[i], inherited: true };
      }
    }
    return null;
  }, [currentNode, safeIdx, timeline]);

  const effectiveMCPContext = useMemo(() => {
    if (!currentNode) return null;
    if (currentNode.mcp) return { node: currentNode, inherited: false };
    for (let i = safeIdx - 1; i >= Math.max(0, safeIdx - 2); i--) {
      if (timeline[i]?.mcp) {
        return { node: timeline[i], inherited: true };
      }
    }
    return null;
  }, [currentNode, safeIdx, timeline]);

  // 实时从 WASM 计算当前步增量 Diff、自 Root 累计 Diff 以及完整快照树 Diff
  useEffect(() => {
    if (!capsuleId || !currentNode) return;
    let cancelled = false;
    setFsLoading(true);

    const prevId = prevNode ? prevNode.id : '';
    const rootId = rootNode && rootNode.id !== currentNode.id ? rootNode.id : '';

    Promise.all([
      wasmBridge.diffFS(capsuleId, prevId, currentNode.id).catch(() => [] as FSDiffEntry[]),
      (rootId
        ? wasmBridge.diffFS(capsuleId, rootId, currentNode.id)
        : wasmBridge.diffFS(capsuleId, '', currentNode.id)
      ).catch(() => [] as FSDiffEntry[]),
      wasmBridge.diffFS(capsuleId, '', currentNode.id).catch(() => [] as FSDiffEntry[]),
    ])
      .then(([sDiff, cDiff, snapDiff]) => {
        if (cancelled) return;
        setStepDiffs(sDiff);
        setCumulativeDiffs(cDiff);
        setSnapshotDiffs(snapDiff);

        // 智能选中默认文件：优先当前步有修改的文件，其次累计有修改的文件，最后树中首个文件
        setSelectedFilePath((prevSelected) => {
          if (sDiff.length > 0) {
            const keep = sDiff.find((d) => d.path === prevSelected);
            return keep ? keep.path : sDiff[0].path;
          }
          if (cDiff.length > 0) {
            const keep = cDiff.find((d) => d.path === prevSelected);
            return keep ? keep.path : cDiff[0].path;
          }
          if (snapDiff.length > 0) {
            const keep = snapDiff.find((d) => d.path === prevSelected);
            return keep ? keep.path : snapDiff[0].path;
          }
          return '';
        });
      })
      .catch(() => {
        if (!cancelled) {
          setStepDiffs([]);
          setCumulativeDiffs([]);
          setSnapshotDiffs([]);
        }
      })
      .finally(() => {
        if (!cancelled) setFsLoading(false);
      });

    return () => {
      cancelled = true;
    };
  }, [capsuleId, currentNode, prevNode, rootNode]);

  // 合并 dag.fsTrees[currentNode.id] 与 snapshotDiffs 组装完整 Merkle 文件树列表
  const merkleFiles: Array<
    MerkleFileEntry & {
      stepStatus?: 'added' | 'modified' | 'deleted';
      cumStatus?: 'added' | 'modified' | 'deleted';
      linesAdded: number;
      linesRemoved: number;
    }
  > = useMemo(() => {
    if (!currentNode) return [];
    const stepMap = new Map(stepDiffs.map((d) => [d.path, d]));
    const cumMap = new Map(cumulativeDiffs.map((d) => [d.path, d]));
    const treeFromDag = dag.fsTrees?.[currentNode.id] || [];

    const byPath = new Map<
      string,
      MerkleFileEntry & {
        stepStatus?: 'added' | 'modified' | 'deleted';
        cumStatus?: 'added' | 'modified' | 'deleted';
        linesAdded: number;
        linesRemoved: number;
      }
    >();

    for (const f of treeFromDag) {
      const st = stepMap.get(f.path);
      const cm = cumMap.get(f.path);
      byPath.set(f.path, {
        path: f.path,
        hash: f.hash,
        size: f.size,
        stepStatus: st?.status,
        cumStatus: cm?.status,
        linesAdded: st?.linesAdded ?? cm?.linesAdded ?? 0,
        linesRemoved: st?.linesRemoved ?? cm?.linesRemoved ?? 0,
      });
    }

    for (const snap of snapshotDiffs) {
      if (!byPath.has(snap.path)) {
        const st = stepMap.get(snap.path);
        const cm = cumMap.get(snap.path);
        byPath.set(snap.path, {
          path: snap.path,
          hash: snap.newHash || snap.oldHash,
          size: snap.unifiedDiff.length,
          stepStatus: st?.status,
          cumStatus: cm?.status,
          linesAdded: st?.linesAdded ?? cm?.linesAdded ?? snap.linesAdded,
          linesRemoved: st?.linesRemoved ?? cm?.linesRemoved ?? snap.linesRemoved,
        });
      }
    }

    // 把本步被删除的文件也显示在文件树中以便查看红删 Diff
    for (const st of stepDiffs) {
      if (st.status === 'deleted' && !byPath.has(st.path)) {
        byPath.set(st.path, {
          path: st.path,
          hash: st.oldHash,
          size: 0,
          stepStatus: 'deleted',
          cumStatus: 'deleted',
          linesAdded: st.linesAdded,
          linesRemoved: st.linesRemoved,
        });
      }
    }

    return Array.from(byPath.values()).sort((a, b) => {
      // 当前步有变更的文件排在顶部，方便第一时间检视
      const aChanged = a.stepStatus ? 0 : 1;
      const bChanged = b.stepStatus ? 0 : 1;
      if (aChanged !== bChanged) return aChanged - bChanged;
      return a.path.localeCompare(b.path);
    });
  }, [currentNode, dag.fsTrees, stepDiffs, cumulativeDiffs, snapshotDiffs]);

  // 根据选中的文件与 Diff 模式获取最终展示的 Unified Diff
  const activeDiffObj: { entry: FSDiffEntry | null; effectiveScope: string } =
    useMemo(() => {
      const target = selectedFilePath;
      const fromStep = stepDiffs.find((d) => d.path === target);
      const fromCum = cumulativeDiffs.find((d) => d.path === target);
      const fromSnap = snapshotDiffs.find((d) => d.path === target);

      if (diffScope === 'step') {
        if (fromStep) return { entry: fromStep, effectiveScope: 'Step Delta (t-1 → t)' };
        if (fromCum) return { entry: fromCum, effectiveScope: 'Unchanged at Step t • Showing Root → t Delta' };
        if (fromSnap) return { entry: fromSnap, effectiveScope: 'Unchanged at Step t • Showing Merkle Blob Snapshot' };
      } else if (diffScope === 'cumulative') {
        if (fromCum) return { entry: fromCum, effectiveScope: 'Cumulative Delta (Root → t)' };
        if (fromSnap) return { entry: fromSnap, effectiveScope: 'Merkle Blob Snapshot' };
      } else {
        if (fromSnap) return { entry: fromSnap, effectiveScope: 'Full Merkle Blob Snapshot (Empty → t)' };
      }
      return { entry: null, effectiveScope: 'No diff' };
    }, [selectedFilePath, diffScope, stepDiffs, cumulativeDiffs, snapshotDiffs]);

  const copyText = (id: string, text: string) => {
    const fallbackCopy = () => {
      const ta = document.createElement('textarea');
      ta.value = text;
      ta.setAttribute('readonly', 'true');
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      try {
        document.execCommand('copy');
      } catch {
        // 无剪贴板权限环境静默兜底
      } finally {
        document.body.removeChild(ta);
      }
    };
    if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      void navigator.clipboard.writeText(text).catch(() => fallbackCopy());
    } else {
      fallbackCopy();
    }
    setCopiedId(id);
    setTimeout(() => setCopiedId(''), 1400);
  };

  if (!currentNode) {
    return (
      <div className="flex h-full items-center justify-center font-mono text-sm text-slate-400">
        No execution nodes loaded in active timeline.
      </div>
    );
  }

  const llmSnap = effectiveLLMContext?.node.llm;
  const mcpSnap = effectiveMCPContext?.node.mcp;

  // 组装标准 MCP JSON-RPC 2.0 报文展示
  const jsonRpcRequest = mcpSnap
    ? JSON.stringify(
        {
          jsonrpc: '2.0',
          id: `rpc-step-${effectiveMCPContext?.node.step}`,
          method: mcpSnap.method || 'tools/call',
          params: {
            name: mcpSnap.toolName,
            arguments: mcpSnap.params ?? {},
          },
        },
        null,
        2
      )
    : '';

  const jsonRpcResponse = mcpSnap
    ? JSON.stringify(
        mcpSnap.error
          ? {
              jsonrpc: '2.0',
              id: `rpc-step-${effectiveMCPContext?.node.step}`,
              error: { code: -32000, message: mcpSnap.error },
            }
          : {
              jsonrpc: '2.0',
              id: `rpc-step-${effectiveMCPContext?.node.step}`,
              result: (() => {
                try {
                  return JSON.parse(mcpSnap.result);
                } catch {
                  return { content: mcpSnap.result };
                }
              })(),
            },
        null,
        2
      )
    : '';

  return (
    <div className="grid h-full min-h-0 grid-cols-1 lg:grid-cols-12 divide-y lg:divide-y-0 lg:divide-x divide-space-800 overflow-hidden font-mono">
      {/* 第 1 栏（4 列）：LLM Prompt / Context Window / Assistant Response */}
      <section className="lg:col-span-4 flex min-h-0 flex-col overflow-hidden bg-space-900/50">
        <div className="flex items-center justify-between border-b border-space-800 bg-space-950/70 px-3.5 py-2">
          <div className="flex items-center gap-2">
            <MessageSquare className="h-4 w-4 text-signal-cyan" />
            <span className="text-xs font-bold tracking-wide text-slate-100">
              LLM CONTEXT &amp; RESPONSE
            </span>
          </div>
          {effectiveLLMContext && (
            <span className="rounded border border-cyan-500/30 bg-cyan-950/30 px-2 py-0.5 text-[10px] text-signal-cyan">
              {effectiveLLMContext.inherited
                ? `Inherited @ Step #${effectiveLLMContext.node.step}`
                : `Active @ Step #${currentNode.step}`}
            </span>
          )}
        </div>

        <div className="flex-1 overflow-y-auto p-3 space-y-3 text-xs">
          {llmSnap ? (
            <>
              {/* 模型与 Token 计量条 */}
              <div className="grid grid-cols-3 gap-1.5 rounded-lg border border-space-750 bg-space-950 p-2.5 text-[11px] tabular-nums">
                <div>
                  <div className="text-slate-500">Provider / Model</div>
                  <div className="truncate font-semibold text-signal-cyan">
                    {llmSnap.provider} • {llmSnap.model}
                  </div>
                </div>
                <div>
                  <div className="text-slate-500">In / Cached / Out</div>
                  <div className="font-semibold text-slate-200">
                    {formatTokens(llmSnap.inputTokens)} /{' '}
                    <span className="text-signal-emerald">
                      {formatTokens(llmSnap.cachedTokens)}
                    </span>{' '}
                    / {formatTokens(llmSnap.outputTokens)}
                  </div>
                </div>
                <div>
                  <div className="text-slate-500">TTFT / Total / USD</div>
                  <div className="font-semibold text-signal-amber">
                    {llmSnap.ttftMs}ms / {llmSnap.latencyMs}ms •{' '}
                    {formatUSD(llmSnap.costUSD)}
                  </div>
                </div>
              </div>

              {/* System Prompt */}
              {llmSnap.systemPrompt && (
                <div className="rounded-lg border border-cyan-500/25 bg-space-950/90 p-2.5">
                  <div className="mb-1 flex items-center justify-between text-[10px] uppercase tracking-wider text-signal-cyan">
                    <span>SYSTEM PROMPT</span>
                    <button
                      type="button"
                      onClick={() => copyText('sys', llmSnap.systemPrompt)}
                      className="text-slate-400 hover:text-white"
                    >
                      {copiedId === 'sys' ? (
                        <Check className="h-3 w-3 text-signal-emerald" />
                      ) : (
                        <Copy className="h-3 w-3" />
                      )}
                    </button>
                  </div>
                  <pre className="max-h-32 overflow-auto whitespace-pre-wrap text-[11px] leading-relaxed text-slate-300">
                    {llmSnap.systemPrompt}
                  </pre>
                </div>
              )}

              {/* Tools Schema 摘要 */}
              {llmSnap.tools.length > 0 && (
                <div className="rounded-lg border border-space-750 bg-space-950/70 p-2.5">
                  <div className="mb-1.5 text-[10px] uppercase tracking-wider text-slate-400">
                    Registered Tool Schemas ({llmSnap.tools.length})
                  </div>
                  <div className="flex flex-wrap gap-1">
                    {llmSnap.tools.map((t, idx) => (
                      <span
                        key={`${t.name}-${idx}`}
                        title={t.description}
                        className="rounded border border-amber-500/30 bg-amber-950/20 px-1.5 py-0.5 text-[10px] text-amber-200"
                      >
                        {idx + 1}. {t.name}()
                      </span>
                    ))}
                  </div>
                </div>
              )}

              {/* 对话消息栈 */}
              <div className="space-y-2">
                <div className="text-[10px] uppercase tracking-wider text-slate-400">
                  Context Message Window ({llmSnap.messages.length} turns)
                </div>
                {llmSnap.messages.slice(-8).map((msg, idx) => {
                  const roleBadge =
                    msg.role === 'assistant'
                      ? 'border-cyan-500/30 bg-cyan-950/25 text-cyan-200'
                      : msg.role === 'tool'
                        ? 'border-amber-500/30 bg-amber-950/20 text-amber-200'
                        : 'border-space-700 bg-space-950 text-slate-200';
                  return (
                    <div
                      key={idx}
                      className={`rounded-lg border p-2.5 ${roleBadge}`}
                    >
                      <div className="mb-1 flex items-center justify-between text-[10px] font-bold uppercase opacity-80">
                        <span>
                          {msg.role}
                          {msg.toolName ? ` • ${msg.toolName}` : ''}
                        </span>
                        {msg.toolCallId && (
                          <span className="opacity-70">{msg.toolCallId}</span>
                        )}
                      </div>
                      <pre className="max-h-32 overflow-auto whitespace-pre-wrap text-[11px] leading-relaxed">
                        {msg.content}
                      </pre>
                    </div>
                  );
                })}
              </div>

              {/* Assistant Response & ToolCalls */}
              {(llmSnap.responseText || llmSnap.toolCalls.length > 0) && (
                <div className="rounded-lg border border-emerald-500/35 bg-emerald-950/15 p-2.5">
                  <div className="mb-1 text-[10px] font-bold uppercase tracking-wider text-signal-emerald">
                    ASSISTANT OUTPUT @ STEP #{effectiveLLMContext?.node.step}
                  </div>
                  {llmSnap.responseText && (
                    <pre className="max-h-40 overflow-auto whitespace-pre-wrap text-[11px] leading-relaxed text-slate-100">
                      {llmSnap.responseText}
                    </pre>
                  )}
                  {llmSnap.toolCalls.length > 0 && (
                    <div className="mt-2 space-y-1.5 border-t border-emerald-500/20 pt-2">
                      {llmSnap.toolCalls.map((tc) => (
                        <div
                          key={tc.id}
                          className="rounded bg-space-950/90 p-2 text-[11px]"
                        >
                          <div className="font-bold text-signal-amber">
                            → {tc.name}({tc.id})
                          </div>
                          <pre className="mt-1 overflow-auto whitespace-pre-wrap text-[10px] text-slate-300">
                            {tc.arguments}
                          </pre>
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              )}
            </>
          ) : (
            <div className="rounded-lg border border-space-800 bg-space-950/60 p-6 text-center text-slate-500">
              No LLM prompt snapshot recorded at or prior to Step #{currentNode.step}.
            </div>
          )}
        </div>
      </section>

      {/* 第 2 栏（3 列）：MCP JSON-RPC 2.0 载荷与确定性断言探针 */}
      <section className="lg:col-span-3 flex min-h-0 flex-col overflow-hidden bg-space-900/30">
        <div className="flex items-center justify-between border-b border-space-800 bg-space-950/70 px-3.5 py-2">
          <div className="flex items-center gap-2">
            <Wrench className="h-4 w-4 text-signal-amber" />
            <span className="text-xs font-bold tracking-wide text-slate-100">
              MCP JSON-RPC 2.0 WIRE
            </span>
          </div>
          {mcpSnap && (
            <span className="rounded border border-amber-500/30 bg-amber-950/30 px-2 py-0.5 text-[10px] text-signal-amber tabular-nums">
              {mcpSnap.durationMs}ms
            </span>
          )}
        </div>

        <div className="flex-1 overflow-y-auto p-3 space-y-3 text-xs">
          {mcpSnap ? (
            <>
              <div className="rounded-lg border border-amber-500/30 bg-space-950 p-2.5">
                <div className="flex items-center justify-between text-[11px]">
                  <span className="font-bold text-signal-amber">
                    {mcpSnap.method} → {mcpSnap.toolName || 'tool'}
                  </span>
                  <span className="text-[10px] text-slate-400">
                    Step #{effectiveMCPContext?.node.step}
                  </span>
                </div>
              </div>

              {/* JSON-RPC Request */}
              <div className="rounded-lg border border-space-750 bg-[#070A0F] p-2.5">
                <div className="mb-1 flex items-center justify-between text-[10px] uppercase tracking-wider text-cyan-300">
                  <span>→ JSON-RPC REQUEST</span>
                  <button
                    type="button"
                    onClick={() => copyText('rpc-req', jsonRpcRequest)}
                    className="text-slate-400 hover:text-white"
                  >
                    {copiedId === 'rpc-req' ? (
                      <Check className="h-3 w-3 text-signal-emerald" />
                    ) : (
                      <Copy className="h-3 w-3" />
                    )}
                  </button>
                </div>
                <pre className="max-h-48 overflow-auto whitespace-pre-wrap text-[11px] text-slate-200">
                  {jsonRpcRequest}
                </pre>
              </div>

              {/* JSON-RPC Response */}
              <div
                className={`rounded-lg border p-2.5 ${
                  mcpSnap.error
                    ? 'border-rose-500/45 bg-rose-950/20'
                    : 'border-emerald-500/35 bg-[#070A0F]'
                }`}
              >
                <div className="mb-1 flex items-center justify-between text-[10px] uppercase tracking-wider">
                  <span
                    className={
                      mcpSnap.error ? 'text-signal-crimson font-bold' : 'text-signal-emerald'
                    }
                  >
                    ← JSON-RPC {mcpSnap.error ? 'ERROR' : 'RESULT'}
                  </span>
                  <button
                    type="button"
                    onClick={() => copyText('rpc-res', jsonRpcResponse)}
                    className="text-slate-400 hover:text-white"
                  >
                    {copiedId === 'rpc-res' ? (
                      <Check className="h-3 w-3 text-signal-emerald" />
                    ) : (
                      <Copy className="h-3 w-3" />
                    )}
                  </button>
                </div>
                <pre className="max-h-64 overflow-auto whitespace-pre-wrap text-[11px] text-slate-200">
                  {jsonRpcResponse}
                </pre>
              </div>
            </>
          ) : (
            <div className="rounded-lg border border-space-800 bg-space-950/60 p-5 text-center text-slate-500">
              Step #{currentNode.step} ({currentNode.kind}) has no direct MCP RPC frame. Scrub timeline to a tool_call / tool_result step to inspect JSON-RPC traffic.
            </div>
          )}

          {/* 确定性测试/断言输出 */}
          {currentNode.assertion && (
            <div
              className={`rounded-lg border p-3 ${
                currentNode.assertion.passed
                  ? 'border-emerald-500/40 bg-emerald-950/20'
                  : 'border-rose-500/40 bg-rose-950/25'
              }`}
            >
              <div className="flex items-center gap-1.5 font-bold text-slate-100">
                <Terminal className="h-3.5 w-3.5 text-signal-cyan" />
                <span>
                  ASSERTION GATE ({currentNode.assertion.passed ? 'PASS' : 'FAIL'})
                </span>
              </div>
              <div className="mt-1 text-[11px] text-slate-300">
                $ {currentNode.assertion.command} (exit {currentNode.assertion.exitCode})
              </div>
              <pre className="mt-2 max-h-44 overflow-auto whitespace-pre-wrap rounded bg-space-950 p-2 text-[10px] text-slate-200">
                {currentNode.assertion.output}
              </pre>
            </div>
          )}
        </div>
      </section>

      {/* 第 3 栏（5 列）：WASM Merkle 磁盘文件树 + 行级红删绿增 Unified Code Diff */}
      <section className="lg:col-span-5 flex min-h-0 flex-col overflow-hidden bg-space-900/50">
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-space-800 bg-space-950/70 px-3.5 py-2">
          <div className="flex items-center gap-2">
            <HardDrive className="h-4 w-4 text-signal-emerald" />
            <span className="text-xs font-bold tracking-wide text-slate-100">
              MERKLE FS TREE &amp; UNIFIED DIFF
            </span>
            <span className="rounded border border-emerald-500/30 bg-emerald-950/25 px-1.5 py-0.5 text-[10px] text-emerald-300">
              root:{shortHash(currentNode.fsTreeHash, 10)}
            </span>
          </div>

          {/* Diff 对比基准切换：单步增量 / 自 Root 累计 / 全量文件内容快照 */}
          <div className="flex items-center gap-1 rounded-md border border-space-750 bg-space-900 p-0.5 text-[10px]">
            {(
              [
                { id: 'step', label: `Step (${stepDiffs.length})` },
                { id: 'cumulative', label: `Root→t (${cumulativeDiffs.length})` },
                { id: 'snapshot', label: 'Blob View' },
              ] as Array<{ id: DiffScope; label: string }>
            ).map((m) => (
              <button
                key={m.id}
                type="button"
                onClick={() => setDiffScope(m.id)}
                className={`rounded px-2 py-0.5 font-semibold transition ${
                  diffScope === m.id
                    ? 'bg-cyan-500/20 text-signal-cyan'
                    : 'text-slate-400 hover:text-slate-200'
                }`}
              >
                {m.label}
              </button>
            ))}
          </div>
        </div>

        {/* 上半区：Merkle 磁盘文件树目录表 */}
        <div className="max-h-48 shrink-0 overflow-y-auto border-b border-space-800 bg-space-950/60 p-2">
          <div className="mb-1 flex items-center justify-between px-2 text-[10px] uppercase tracking-wider text-slate-500">
            <span className="flex items-center gap-1">
              <FolderTree className="h-3 w-3 text-signal-emerald" />
              Workspace Merkle Tree ({merkleFiles.length} files)
            </span>
            <span>SHA-256 Blob • Step Delta</span>
          </div>
          {merkleFiles.length === 0 ? (
            <div className="py-4 text-center text-xs text-slate-500">
              {fsLoading
                ? 'Reading Merkle tree from Go WASM...'
                : 'No tracked files in Merkle snapshot.'}
            </div>
          ) : (
            <div className="space-y-0.5">
              {merkleFiles.map((file) => {
                const selected = file.path === selectedFilePath;
                const badgeStatus = file.stepStatus || file.cumStatus;
                return (
                  <button
                    key={file.path}
                    type="button"
                    onClick={() => setSelectedFilePath(file.path)}
                    className={`flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left text-xs transition ${
                      selected
                        ? 'bg-cyan-500/15 text-signal-cyan border border-cyan-500/40'
                        : 'hover:bg-space-850 text-slate-300 border border-transparent'
                    }`}
                  >
                    <div className="flex min-w-0 items-center gap-2">
                      {file.stepStatus === 'added' ? (
                        <FilePlus className="h-3.5 w-3.5 shrink-0 text-signal-emerald" />
                      ) : file.stepStatus === 'deleted' ? (
                        <FileMinus className="h-3.5 w-3.5 shrink-0 text-signal-crimson" />
                      ) : (
                        <FileCode
                          className={`h-3.5 w-3.5 shrink-0 ${
                            file.stepStatus === 'modified'
                              ? 'text-signal-amber'
                              : 'text-slate-500'
                          }`}
                        />
                      )}
                      <span className="truncate font-medium">{file.path}</span>
                      {file.stepStatus && (
                        <span
                          className={`rounded px-1 text-[9px] font-bold uppercase ${
                            file.stepStatus === 'added'
                              ? 'bg-emerald-500/20 text-signal-emerald'
                              : file.stepStatus === 'deleted'
                                ? 'bg-rose-500/20 text-signal-crimson'
                                : 'bg-amber-500/20 text-signal-amber'
                          }`}
                        >
                          STEP {file.stepStatus[0].toUpperCase()}
                        </span>
                      )}
                      {!file.stepStatus && badgeStatus && (
                        <span className="rounded bg-space-800 px-1 text-[9px] text-slate-400">
                          {badgeStatus[0].toUpperCase()}
                        </span>
                      )}
                    </div>

                    <div className="flex shrink-0 items-center gap-2 text-[10px] tabular-nums">
                      {(file.linesAdded > 0 || file.linesRemoved > 0) && (
                        <span>
                          <span className="text-signal-emerald">
                            +{file.linesAdded}
                          </span>{' '}
                          <span className="text-signal-crimson">
                            -{file.linesRemoved}
                          </span>
                        </span>
                      )}
                      <span className="text-slate-500">
                        {shortHash(file.hash, 8)}
                      </span>
                    </div>
                  </button>
                );
              })}
            </div>
          )}
        </div>

        {/* 下半区：行级红删绿增 Unified Code Diff 查看器 */}
        <div className="flex min-h-0 flex-1 flex-col overflow-hidden p-3">
          <div className="mb-2 flex flex-wrap items-center justify-between gap-2 text-xs">
            <div className="flex items-center gap-1.5 min-w-0">
              <Code2 className="h-3.5 w-3.5 shrink-0 text-signal-cyan" />
              <span className="truncate font-bold text-slate-100">
                {activeDiffObj.entry?.path || selectedFilePath || 'Select a file'}
              </span>
            </div>
            <div className="flex items-center gap-2 text-[10px] text-slate-400">
              <span>{activeDiffObj.effectiveScope}</span>
              {activeDiffObj.entry && (
                <span className="flex items-center gap-1 text-emerald-300">
                  <CheckCircle2 className="h-3 w-3" /> WASM Verified
                </span>
              )}
            </div>
          </div>

          <div className="min-h-0 flex-1 overflow-auto">
            {fsLoading ? (
              <div className="py-10 text-center text-xs text-slate-400">
                Computing line-level Unified Diff via Go WASM...
              </div>
            ) : (
              <UnifiedDiffBlock
                unifiedDiff={activeDiffObj.entry?.unifiedDiff || ''}
                emptyText="No filesystem diff recorded at this node."
                maxHeightClass="h-full"
              />
            )}
          </div>
        </div>
      </section>
    </div>
  );
};
