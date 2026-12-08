// ChronoDAG Go WebAssembly 强类型桥接层
// 动态加载 ./wasm/wasm_exec.js 与 ./wasm/chronodag.wasm，100% 驱动真实 Go 内核计算，严禁任何 Mock 数据绕过

import type {
  AblationBlockEntry,
  AssertionResult,
  BackendPolicy,
  BisectSearchStep,
  BranchInfo,
  BranchStatus,
  BuiltinCapsuleMeta,
  CapsuleSummary,
  CausalBisectResult,
  ChatMessage,
  CompilerPassDiff,
  ContextCompileResult,
  CRSScoreEntry,
  DAGTopology,
  ExecutionNode,
  FSDiffEntry,
  IREdge,
  IRNode,
  KVBustEvent,
  KVCacheAnalysis,
  KVPolicyInfo,
  KVStepMetric,
  LLMSnapshot,
  MCPPayload,
  MerkleFileEntry,
  MutationKind,
  MutationSpec,
  NodeKind,
  OptLevel,
  ToolCall,
  ToolDef,
  VirtualPageEntry,
} from '../types/chronodag';

interface GoRuntimeInstance {
  importObject: WebAssembly.Imports;
  run(instance: WebAssembly.Instance): Promise<void>;
}

interface ChronoDAGRawWasmAPI {
  loadCapsule(base64Atrace: string): string;
  getDAG(capsuleId: string): string;
  diffFS(capsuleId: string, nodeA: string, nodeB: string): string;
  analyzeKVCache(capsuleId: string, branch: string, backend: string): string;
  compileContext(
    capsuleId: string,
    branch: string,
    optLevel: string,
    backend: string
  ): string;
  runCausalBisect(capsuleId: string, failedBranch: string): string;
  forkBranch(
    capsuleId: string,
    fromNodeId: string,
    newBranchName: string,
    mutationJson: string
  ): string;
}

declare global {
  interface Window {
    Go?: new () => GoRuntimeInstance;
    ChronoDAG?: ChronoDAGRawWasmAPI;
  }
}

interface WasmEnvelope<T = unknown> {
  ok: boolean;
  data?: T;
  error?: string;
}

export const BUILTIN_CAPSULES: BuiltinCapsuleMeta[] = [
  {
    slug: 'auth-jwt-regression',
    title: 'auth-jwt-regression.atrace',
    tag: 'JWT Auth Regression • 3 Universes',
    path: './capsules/auth-jwt-regression.atrace',
    accent: 'crimson',
  },
  {
    slug: 'kv-cache-avalanche',
    title: 'kv-cache-avalanche.atrace',
    tag: 'Multi-MCP KV Prefix Avalanche',
    path: './capsules/kv-cache-avalanche.atrace',
    accent: 'amber',
  },
  {
    slug: 'infinite-test-loop',
    title: 'infinite-test-loop.atrace',
    tag: 'Dead-Read & Retry Loop Thrashing',
    path: './capsules/infinite-test-loop.atrace',
    accent: 'cyan',
  },
];

type AnyRecord = Record<string, unknown>;

function asObj(val: unknown): AnyRecord {
  return val && typeof val === 'object' && !Array.isArray(val)
    ? (val as AnyRecord)
    : {};
}

function asArr(val: unknown): unknown[] {
  return Array.isArray(val) ? val : [];
}

function pickStr(obj: AnyRecord, ...keys: string[]): string {
  for (const k of keys) {
    const v = obj[k];
    if (typeof v === 'string') return v;
    if (typeof v === 'number') return String(v);
  }
  return '';
}

function pickNum(obj: AnyRecord, ...keys: string[]): number {
  for (const k of keys) {
    const v = obj[k];
    if (typeof v === 'number' && Number.isFinite(v)) return v;
    if (typeof v === 'string' && v.trim() !== '') {
      const n = Number(v);
      if (Number.isFinite(n)) return n;
    }
  }
  return 0;
}

function pickBool(obj: AnyRecord, ...keys: string[]): boolean {
  for (const k of keys) {
    const v = obj[k];
    if (typeof v === 'boolean') return v;
  }
  return false;
}

// 0~1 小数比率转换为 0~100 百分比（若已 > 1 则视为百分比）
export function ratioToPct(raw: number): number {
  if (!Number.isFinite(raw) || raw <= 0) return 0;
  if (raw > 1.0001) return raw;
  return raw * 100;
}

function normalizeToolDef(raw: unknown): ToolDef {
  const to = asObj(raw);
  return {
    name: pickStr(to, 'name', 'Name'),
    description: pickStr(to, 'description', 'Description'),
    schema:
      to.schema && typeof to.schema === 'object'
        ? (to.schema as Record<string, unknown>)
        : undefined,
  };
}

function normalizeMutation(raw: unknown): MutationSpec | undefined {
  if (!raw || typeof raw !== 'object') return undefined;
  const o = asObj(raw);
  const kind = (pickStr(o, 'kind', 'Kind') || 'prompt_edit') as MutationKind;
  return {
    kind,
    target: pickStr(o, 'target', 'Target'),
    before: pickStr(o, 'before', 'Before'),
    after: pickStr(o, 'after', 'After'),
    note: pickStr(o, 'note', 'Note'),
  };
}

function normalizeMessage(raw: unknown): ChatMessage {
  const o = asObj(raw);
  const metaRaw = o.meta ?? o.Meta;
  let meta: Record<string, string> | undefined;
  if (metaRaw && typeof metaRaw === 'object' && !Array.isArray(metaRaw)) {
    meta = {};
    for (const [k, v] of Object.entries(metaRaw as AnyRecord)) {
      meta[k] = String(v ?? '');
    }
  }
  return {
    role: pickStr(o, 'role', 'Role') || 'user',
    content: pickStr(o, 'content', 'Content'),
    toolCallId:
      pickStr(o, 'toolCallID', 'toolCallId', 'tool_call_id') || undefined,
    toolName: pickStr(o, 'toolName', 'tool_name') || undefined,
    meta,
  };
}

function normalizeLLM(raw: unknown): LLMSnapshot | undefined {
  if (!raw || typeof raw !== 'object') return undefined;
  const o = asObj(raw);
  const tools = asArr(o.tools ?? o.Tools).map(normalizeToolDef);
  const messages = asArr(o.messages ?? o.Messages).map(normalizeMessage);
  const toolCalls: ToolCall[] = asArr(
    o.toolCalls ?? o.tool_calls ?? o.ToolCalls
  ).map((tc) => {
    const tco = asObj(tc);
    return {
      id: pickStr(tco, 'id', 'ID'),
      name: pickStr(tco, 'name', 'Name'),
      arguments: pickStr(tco, 'arguments', 'Arguments'),
    };
  });

  return {
    provider: pickStr(o, 'provider', 'Provider') || 'anthropic',
    model: pickStr(o, 'model', 'Model'),
    systemPrompt: pickStr(o, 'systemPrompt', 'system_prompt', 'SystemPrompt'),
    tools,
    messages,
    responseText: pickStr(o, 'responseText', 'response_text', 'ResponseText'),
    toolCalls,
    inputTokens: pickNum(o, 'inputTokens', 'input_tokens', 'InputTokens'),
    outputTokens: pickNum(o, 'outputTokens', 'output_tokens', 'OutputTokens'),
    cachedTokens: pickNum(o, 'cachedTokens', 'cached_tokens', 'CachedTokens'),
    latencyMs: pickNum(o, 'latencyMs', 'latency_ms', 'LatencyMs'),
    ttftMs: pickNum(o, 'ttftMs', 'ttft_ms', 'TTFTMs'),
    costUSD: pickNum(o, 'costUSD', 'costUsd', 'cost_usd', 'CostUSD'),
  };
}

function normalizeMCP(raw: unknown): MCPPayload | undefined {
  if (!raw || typeof raw !== 'object') return undefined;
  const o = asObj(raw);
  const paramsRaw = o.params ?? o.Params;
  return {
    method: pickStr(o, 'method', 'Method') || 'tools/call',
    toolName: pickStr(o, 'toolName', 'tool_name', 'ToolName'),
    params:
      paramsRaw && typeof paramsRaw === 'object' && !Array.isArray(paramsRaw)
        ? (paramsRaw as Record<string, unknown>)
        : undefined,
    result: pickStr(o, 'result', 'Result'),
    error: pickStr(o, 'error', 'Error') || undefined,
    durationMs: pickNum(o, 'durationMs', 'duration_ms', 'DurationMs'),
  };
}

function normalizeAssertion(raw: unknown): AssertionResult | undefined {
  if (!raw || typeof raw !== 'object') return undefined;
  const o = asObj(raw);
  return {
    command: pickStr(o, 'command', 'Command'),
    exitCode: pickNum(o, 'exitCode', 'exit_code', 'ExitCode'),
    passed: pickBool(o, 'passed', 'Passed'),
    output: pickStr(o, 'output', 'Output'),
  };
}

function normalizeNode(raw: unknown): ExecutionNode {
  const o = asObj(raw);
  return {
    id: pickStr(o, 'id', 'ID'),
    parentId: pickStr(o, 'parentID', 'parentId', 'parent_id', 'ParentID'),
    branch: pickStr(o, 'branch', 'Branch') || 'main',
    step: pickNum(o, 'step', 'Step'),
    timestamp: pickStr(o, 'timestamp', 'Timestamp'),
    kind: (pickStr(o, 'kind', 'Kind') || 'llm_request') as NodeKind,
    label: pickStr(o, 'label', 'Label'),
    fsTreeHash: pickStr(o, 'fsTreeHash', 'fs_tree_hash', 'FSTreeHash'),
    llm: normalizeLLM(o.llm ?? o.LLM),
    mcp: normalizeMCP(o.mcp ?? o.MCP),
    assertion: normalizeAssertion(o.assertion ?? o.Assertion),
    mutation: normalizeMutation(o.mutation ?? o.Mutation),
  };
}

function normalizeBranch(raw: unknown, fallbackName = ''): BranchInfo {
  const o = asObj(raw);
  const name = pickStr(o, 'name', 'Name') || fallbackName;
  const statusRaw = pickStr(o, 'status', 'Status') || 'running';
  const status: BranchStatus =
    statusRaw === 'passed' || statusRaw === 'failed' || statusRaw === 'running'
      ? statusRaw
      : 'running';
  return {
    name,
    headNodeId: pickStr(
      o,
      'headNodeID',
      'headNodeId',
      'head_node_id',
      'HeadNodeID'
    ),
    parentBranch: pickStr(o, 'parentBranch', 'parent_branch', 'ParentBranch'),
    forkedFromNodeId: pickStr(
      o,
      'forkedFromNodeID',
      'forkedFromNodeId',
      'forked_from_node_id',
      'ForkedFromNodeID'
    ),
    mutation: normalizeMutation(o.mutation ?? o.Mutation),
    status,
    summary: pickStr(o, 'summary', 'Summary'),
  };
}

function normalizeDAG(raw: unknown, fallbackId = ''): DAGTopology {
  const root = asObj(raw);
  const o =
    root.nodes || root.branches
      ? root
      : root.capsule && typeof root.capsule === 'object'
        ? asObj(root.capsule)
        : root;

  const branchesMap: Record<string, BranchInfo> = {};
  const rawBranches = o.branches ?? o.Branches ?? o.branchMap;
  if (Array.isArray(rawBranches)) {
    for (const item of rawBranches) {
      const b = normalizeBranch(item);
      if (b.name) branchesMap[b.name] = b;
    }
  } else if (rawBranches && typeof rawBranches === 'object') {
    for (const [k, v] of Object.entries(rawBranches as AnyRecord)) {
      branchesMap[k] = normalizeBranch(v, k);
    }
  }

  const nodesMap: Record<string, ExecutionNode> = {};
  const rawNodes = o.nodes ?? o.Nodes;
  if (Array.isArray(rawNodes)) {
    for (const item of rawNodes) {
      const n = normalizeNode(item);
      if (n.id) nodesMap[n.id] = n;
    }
  } else if (rawNodes && typeof rawNodes === 'object') {
    for (const [k, v] of Object.entries(rawNodes as AnyRecord)) {
      const n = normalizeNode(v);
      const id = n.id || k;
      nodesMap[id] = { ...n, id };
    }
  }

  // 解析 getDAG 附带的 fsTrees: Record<nodeID, Array<{path, hash, size}>>
  const fsTrees: Record<string, MerkleFileEntry[]> = {};
  const rawFsTrees = o.fsTrees ?? o.fs_trees;
  if (rawFsTrees && typeof rawFsTrees === 'object' && !Array.isArray(rawFsTrees)) {
    for (const [nodeId, list] of Object.entries(rawFsTrees as AnyRecord)) {
      fsTrees[nodeId] = asArr(list).map((f) => {
        const fo = asObj(f);
        return {
          path: pickStr(fo, 'path', 'Path'),
          hash: pickStr(fo, 'hash', 'Hash'),
          size: pickNum(fo, 'size', 'Size'),
        };
      });
    }
  }

  const branchKeys = Object.keys(branchesMap);
  const defaultBranch =
    pickStr(o, 'defaultBranch', 'default_branch', 'DefaultBranch') ||
    (branchesMap.main ? 'main' : branchKeys[0] || 'main');

  let rootNodeId = pickStr(
    o,
    'rootNodeID',
    'rootNodeId',
    'root_node_id',
    'RootNodeID'
  );
  if (!rootNodeId) {
    const orphan = Object.values(nodesMap).find((n) => !n.parentId);
    if (orphan) rootNodeId = orphan.id;
  }

  return {
    id: pickStr(o, 'id', 'capsuleID', 'capsuleId', 'ID') || fallbackId,
    name: pickStr(o, 'name', 'Name') || fallbackId,
    description: pickStr(o, 'description', 'Description'),
    createdAt: pickStr(o, 'createdAt', 'created_at', 'CreatedAt'),
    rootNodeId,
    defaultBranch,
    branches: branchesMap,
    nodes: nodesMap,
    fsTrees,
  };
}

function normalizeCapsuleSummary(raw: unknown): CapsuleSummary {
  const o = asObj(raw);
  const rawBranches = o.branches ?? o.Branches ?? o.branchMap;
  let branches: string[] = [];
  if (Array.isArray(rawBranches)) {
    branches = rawBranches
      .map((b) =>
        typeof b === 'string' ? b : pickStr(asObj(b), 'name', 'Name')
      )
      .filter(Boolean);
  } else if (rawBranches && typeof rawBranches === 'object') {
    branches = Object.keys(rawBranches as AnyRecord);
  }

  return {
    id: pickStr(o, 'id', 'capsuleID', 'capsuleId', 'ID'),
    name: pickStr(o, 'name', 'Name'),
    description: pickStr(o, 'description', 'Description'),
    version: pickStr(o, 'version', 'Version') || undefined,
    createdAt: pickStr(o, 'createdAt', 'CreatedAt') || undefined,
    rootNodeId: pickStr(o, 'rootNodeID', 'rootNodeId') || undefined,
    branches,
    nodeCount: pickNum(o, 'nodeCount', 'node_count', 'totalNodes'),
    totalCostUSD: pickNum(
      o,
      'totalCostUSD',
      'totalCostUsd',
      'total_cost_usd',
      'costUSD'
    ),
    defaultBranch:
      pickStr(o, 'defaultBranch', 'default_branch') || branches[0] || 'main',
  };
}

function normalizeFSDiffList(raw: unknown): FSDiffEntry[] {
  const list = Array.isArray(raw)
    ? raw
    : Array.isArray(asObj(raw).entries)
      ? asArr(asObj(raw).entries)
      : Array.isArray(asObj(raw).diffs)
        ? asArr(asObj(raw).diffs)
        : [];
  return list.map((item) => {
    const o = asObj(item);
    const statusRaw = pickStr(o, 'status', 'Status') || 'modified';
    const status: 'added' | 'modified' | 'deleted' =
      statusRaw === 'added' || statusRaw === 'deleted' ? statusRaw : 'modified';
    return {
      path: pickStr(o, 'path', 'Path'),
      status,
      oldHash: pickStr(o, 'oldHash', 'old_hash', 'OldHash'),
      newHash: pickStr(o, 'newHash', 'new_hash', 'NewHash'),
      unifiedDiff: pickStr(
        o,
        'unifiedDiff',
        'unified_diff',
        'diff',
        'UnifiedDiff'
      ),
      linesAdded: pickNum(o, 'linesAdded', 'lines_added', 'LinesAdded'),
      linesRemoved: pickNum(o, 'linesRemoved', 'lines_removed', 'LinesRemoved'),
    };
  });
}

function normalizeBustEvent(
  raw: unknown,
  fallbackNodeId = '',
  fallbackStep = 0
): KVBustEvent {
  const o = asObj(raw);
  return {
    nodeId: pickStr(o, 'nodeID', 'nodeId', 'node_id') || fallbackNodeId,
    step: pickNum(o, 'step', 'Step') || fallbackStep,
    divergedByteOffset: pickNum(
      o,
      'divergedByteOffset',
      'diverged_byte_offset'
    ),
    divergedTokenIndex: pickNum(
      o,
      'divergedTokenIndex',
      'diverged_token_index'
    ),
    culpritSection:
      pickStr(o, 'culpritSection', 'culprit_section') || 'system_prefix',
    rootCause: pickStr(o, 'rootCause', 'root_cause') || 'DYNAMIC_TIMESTAMP',
    beforeSnippet: pickStr(o, 'beforeSnippet', 'before_snippet', 'before'),
    afterSnippet: pickStr(o, 'afterSnippet', 'after_snippet', 'after'),
    lostTokens: pickNum(o, 'lostTokens', 'lost_tokens'),
    wastedUSD: pickNum(o, 'wastedUSD', 'wastedUsd', 'wasted_usd'),
    extraTTFTMs: pickNum(o, 'extraTTFTMs', 'extraTtftMs', 'extra_ttft_ms'),
    explanation: pickStr(o, 'explanation', 'detail', 'message'),
  };
}

function normalizeKVCacheAnalysis(
  raw: unknown,
  capsuleId: string,
  branch: string,
  backend: BackendPolicy
): KVCacheAnalysis {
  const o = asObj(raw);

  let policy: KVPolicyInfo | undefined;
  if (o.policy && typeof o.policy === 'object') {
    const po = asObj(o.policy);
    policy = {
      name: pickStr(po, 'name'),
      blockSizeTokens: pickNum(po, 'blockSizeTokens'),
      minPrefixTokens: pickNum(po, 'minPrefixTokens'),
      maxCachedBlocks: pickNum(po, 'maxCachedBlocks'),
      inputUSDPer1M: pickNum(po, 'inputUSDPer1M'),
      cacheReadUSDPer1M: pickNum(po, 'cacheReadUSDPer1M'),
      cacheWriteUSDPer1M: pickNum(po, 'cacheWriteUSDPer1M'),
      prefillTokensPerMs: pickNum(po, 'prefillTokensPerMs'),
    };
  }

  const bustCountByCause: Record<string, number> = {};
  if (o.bustCountByCause && typeof o.bustCountByCause === 'object') {
    for (const [k, v] of Object.entries(o.bustCountByCause as AnyRecord)) {
      bustCountByCause[k] = Number(v) || 0;
    }
  }

  const rawSteps = asArr(o.steps);
  const stepBustAccumulator: KVBustEvent[] = [];

  const steps: KVStepMetric[] = rawSteps.map((s, idx) => {
    const so = asObj(s);
    const nodeId = pickStr(so, 'nodeID', 'nodeId', 'id');
    const stepNum = pickNum(so, 'step') || idx + 1;
    const hitTokens = pickNum(so, 'hitTokens');
    const missTokens = pickNum(so, 'missTokens');
    const totalTokens = pickNum(so, 'totalTokens') || hitTokens + missTokens;
    const hitRate = ratioToPct(pickNum(so, 'hitRate'));
    const wastedUSD = pickNum(so, 'wastedUSD');
    const extraTTFTMs = pickNum(so, 'extraTTFTMs');

    const busts = asArr(so.bustEvents).map((b) =>
      normalizeBustEvent(b, nodeId, stepNum)
    );
    stepBustAccumulator.push(...busts);

    let sectionBreakdown: KVStepMetric['sectionBreakdown'];
    if (so.sectionBreakdown && typeof so.sectionBreakdown === 'object') {
      const sb = asObj(so.sectionBreakdown);
      sectionBreakdown = {
        systemTokens: pickNum(sb, 'systemTokens'),
        toolTokens: pickNum(sb, 'toolTokens'),
        historyTokens: pickNum(sb, 'historyTokens'),
      };
    }

    return {
      nodeId,
      step: stepNum,
      label: pickStr(so, 'label') || `Step ${stepNum}`,
      totalTokens,
      hitTokens,
      missTokens,
      alignedHitBlocks: pickNum(so, 'alignedHitBlocks'),
      hitRate,
      costUSD: pickNum(so, 'actualCostUSD', 'costUSD'),
      wastedUSD,
      estimatedTTFTMs: pickNum(so, 'estimatedTTFTMs'),
      extraTTFTMs,
      sectionBreakdown,
      bustEvents: busts,
    };
  });

  const topBusts = asArr(o.bustEvents).map((b) => normalizeBustEvent(b));
  const allBustEvents =
    topBusts.length > 0 ? topBusts : stepBustAccumulator;

  const totalHitTokens =
    pickNum(o, 'totalHitTokens') ||
    steps.reduce((acc, s) => acc + s.hitTokens, 0);
  const totalMissTokens =
    pickNum(o, 'totalMissTokens') ||
    steps.reduce((acc, s) => acc + s.missTokens, 0);
  const totalTokens =
    pickNum(o, 'totalInputTokens', 'totalTokens') ||
    totalHitTokens + totalMissTokens;

  const overallHitRate =
    o.hitRate !== undefined
      ? ratioToPct(pickNum(o, 'hitRate', 'overallHitRate'))
      : totalTokens > 0
        ? (totalHitTokens / totalTokens) * 100
        : 0;

  return {
    capsuleId: pickStr(o, 'capsuleID', 'capsuleId') || capsuleId,
    branch: pickStr(o, 'branch') || branch,
    backend: (pickStr(o, 'backend') || backend) as BackendPolicy,
    policy,
    overallHitRate,
    totalHitTokens,
    totalMissTokens,
    totalTokens,
    totalCostUSD:
      pickNum(o, 'totalCostUSD') || steps.reduce((a, s) => a + s.costUSD, 0),
    totalWastedUSD:
      pickNum(o, 'wastedUSD', 'totalWastedUSD') ||
      steps.reduce((a, s) => a + s.wastedUSD, 0),
    totalExtraTTFTMs:
      pickNum(o, 'extraTTFTMs', 'totalExtraTTFTMs') ||
      steps.reduce((a, s) => a + s.extraTTFTMs, 0),
    bustCount: allBustEvents.length,
    bustCountByCause,
    steps,
    allBustEvents,
  };
}

function normalizeCompileResult(
  raw: unknown,
  capsuleId: string,
  branch: string,
  optLevel: OptLevel,
  backend: BackendPolicy
): ContextCompileResult {
  const o = asObj(raw);
  const beforeTokens = pickNum(o, 'beforeTokens');
  const afterTokens = pickNum(o, 'afterTokens');
  const savedTokens =
    pickNum(o, 'savedTokens') || Math.max(0, beforeTokens - afterTokens);
  const reductionPct = pickNum(o, 'reductionPct');

  const beforeCacheHitRate = ratioToPct(pickNum(o, 'beforeCacheHitRate'));
  const afterCacheHitRate = ratioToPct(pickNum(o, 'afterCacheHitRate'));

  const beforeCostUSD = pickNum(o, 'beforeCostUSD');
  const afterCostUSD = pickNum(o, 'afterCostUSD');
  const savedCostUSD = Math.max(0, beforeCostUSD - afterCostUSD);
  const savingsPct = pickNum(o, 'savingsPct');

  const passesApplied = asArr(o.passesApplied).map((p) =>
    typeof p === 'string' ? p : pickStr(asObj(p), 'pass', 'name')
  );

  // 对齐 #7: diffs: Array<{ pass, step, target, before, after, tokensBefore, tokensAfter, savedTokens, reason }>
  const diffs: CompilerPassDiff[] = asArr(o.diffs).map((d) => {
    const doObj = asObj(d);
    return {
      passName: pickStr(doObj, 'pass', 'passName', 'name') || 'CompilerPass',
      step: pickNum(doObj, 'step'),
      target: pickStr(doObj, 'target', 'resourceKey'),
      beforePreview: pickStr(doObj, 'before', 'beforePreview'),
      afterPreview: pickStr(doObj, 'after', 'afterPreview'),
      tokensBefore: pickNum(doObj, 'tokensBefore'),
      tokensAfter: pickNum(doObj, 'tokensAfter'),
      savedTokens: pickNum(doObj, 'savedTokens'),
      reason: pickStr(doObj, 'reason', 'description'),
    };
  });

  // 对齐 #7: irNodes: Array<{ id, kind, step, messageIndex, role, resourceKey, contentHash, originalTokens, compiledTokens, status, passApplied, preview }>
  const irNodes: IRNode[] = asArr(o.irNodes).map((n, idx) => {
    const no = asObj(n);
    return {
      id: pickStr(no, 'id', 'ID') || `ir-${idx}`,
      kind: pickStr(no, 'kind') || 'UserTurn',
      step: pickNum(no, 'step'),
      messageIndex: pickNum(no, 'messageIndex'),
      role: pickStr(no, 'role'),
      resourceKey: pickStr(no, 'resourceKey', 'target', 'label'),
      contentHash: pickStr(no, 'contentHash', 'hash'),
      originalTokens: pickNum(no, 'originalTokens', 'tokens'),
      compiledTokens: pickNum(no, 'compiledTokens', 'afterTokens'),
      status: pickStr(no, 'status') || 'kept',
      passApplied: pickStr(no, 'passApplied'),
      preview: pickStr(no, 'preview'),
    };
  });

  // 对齐 #7: irEdges: Array<{ from, to, kind, resource }>
  const irEdges: IREdge[] = asArr(o.irEdges).map((e) => {
    const eo = asObj(e);
    return {
      from: pickStr(eo, 'from'),
      to: pickStr(eo, 'to'),
      kind: pickStr(eo, 'kind', 'relation') || 'depends_on',
      resource: pickStr(eo, 'resource'),
    };
  });

  // 对齐 #7: pageDirectory: Array<{ pageID, kind, resourceKey, summary, originalTokens }>
  const pageDirectory: VirtualPageEntry[] = asArr(o.pageDirectory).map((p) => {
    const po = asObj(p);
    return {
      pageId: pickStr(po, 'pageID', 'pageId', 'id'),
      kind: pickStr(po, 'kind'),
      resourceKey: pickStr(po, 'resourceKey'),
      summary: pickStr(po, 'summary'),
      originalTokens: pickNum(po, 'originalTokens'),
    };
  });

  return {
    capsuleId: pickStr(o, 'capsuleID', 'capsuleId') || capsuleId,
    branch: pickStr(o, 'branch') || branch,
    optLevel: (pickStr(o, 'optLevel') || optLevel) as OptLevel,
    backend: (pickStr(o, 'backend') || backend) as BackendPolicy,
    beforeTokens,
    afterTokens,
    savedTokens,
    reductionPct,
    beforeCacheHitRate,
    afterCacheHitRate,
    beforeCostUSD,
    afterCostUSD,
    savedCostUSD,
    savingsPct,
    beforeTTFTMs: pickNum(o, 'beforeTTFTMs'),
    afterTTFTMs: pickNum(o, 'afterTTFTMs'),
    ttftSpeedup: pickNum(o, 'ttftSpeedup') || 1,
    passesApplied,
    diffs,
    originalSystemPrompt: pickStr(o, 'originalSystemPrompt'),
    compiledSystemPrompt: pickStr(o, 'compiledSystemPrompt'),
    originalTools: asArr(o.originalTools).map(normalizeToolDef),
    compiledTools: asArr(o.compiledTools).map(normalizeToolDef),
    rawMessages: asArr(o.originalMessages ?? o.rawMessages).map(
      normalizeMessage
    ),
    compiledMessages: asArr(o.compiledMessages).map(normalizeMessage),
    irNodes,
    irEdges,
    pageDirectory,
  };
}

function normalizeCausalBisect(
  raw: unknown,
  capsuleId: string,
  failedBranch: string
): CausalBisectResult {
  const o = asObj(raw);

  // 对齐 #7: searchSteps: Array<{ iteration, lowStep, midStep, highStep, testedNodeID, passed, reason }>
  const searchSteps: BisectSearchStep[] = asArr(o.searchSteps).map((s, idx) => {
    const so = asObj(s);
    const passed =
      typeof so.passed === 'boolean'
        ? so.passed
        : pickStr(so, 'verdict', 'status') === 'passed';
    return {
      iteration: pickNum(so, 'iteration') || idx + 1,
      low: pickNum(so, 'lowStep', 'low'),
      mid: pickNum(so, 'midStep', 'mid'),
      high: pickNum(so, 'highStep', 'high'),
      testedNodeId: pickStr(so, 'testedNodeID', 'testedNodeId', 'nodeID'),
      passed,
      verdict: passed ? 'passed' : 'failed',
      reason: pickStr(so, 'reason'),
    };
  });

  // 对齐 #7: minimalPoisonBlocks: string[], contextAblation: Array<{ blockID, kind, sourceStep, tokens, isPoison, impactScore, preview }>
  const minimalPoisonBlockIds = asArr(o.minimalPoisonBlocks)
    .map((x) => (typeof x === 'string' ? x : pickStr(asObj(x), 'blockID', 'id')))
    .filter(Boolean);
  const poisonSet = new Set(minimalPoisonBlockIds);

  let ablationBlocks: AblationBlockEntry[] = [];
  if (Array.isArray(o.contextAblation)) {
    ablationBlocks = o.contextAblation.map((b, idx) => {
      const bo = asObj(b);
      const blockId = pickStr(bo, 'blockID', 'blockId', 'id') || `blk-${idx + 1}`;
      const isPoison =
        typeof bo.isPoison === 'boolean'
          ? bo.isPoison
          : poisonSet.has(blockId);
      return {
        blockId,
        kind: pickStr(bo, 'kind') || 'context',
        sourceStep: pickNum(bo, 'sourceStep', 'step'),
        tokens: pickNum(bo, 'tokens'),
        isPoison,
        impactScore: pickNum(bo, 'impactScore', 'score'),
        preview: pickStr(bo, 'preview', 'snippet', 'content'),
      };
    });
  } else if (o.contextAblation && typeof o.contextAblation === 'object') {
    const ablObj = asObj(o.contextAblation);
    ablationBlocks = asArr(
      ablObj.blocks ?? ablObj.minimalPoisonBlocks ?? ablObj.ablationBlocks
    ).map((b, idx) => {
      const bo = asObj(b);
      const blockId = pickStr(bo, 'blockID', 'blockId', 'id') || `blk-${idx + 1}`;
      return {
        blockId,
        kind: pickStr(bo, 'kind') || 'context',
        sourceStep: pickNum(bo, 'sourceStep', 'step'),
        tokens: pickNum(bo, 'tokens'),
        isPoison:
          typeof bo.isPoison === 'boolean' ? bo.isPoison : true,
        impactScore: pickNum(bo, 'impactScore', 'score') || 1,
        preview: pickStr(bo, 'preview', 'snippet', 'content'),
      };
    });
  }

  const crsScores: CRSScoreEntry[] = asArr(o.crsScores).map((c) => {
    const co = asObj(c);
    return {
      nodeId: pickStr(co, 'nodeID', 'nodeId', 'id'),
      step: pickNum(co, 'step'),
      kind: pickStr(co, 'kind') || 'step',
      label: pickStr(co, 'label') || `Step ${pickNum(co, 'step')}`,
      score: pickNum(co, 'score'),
      reason: pickStr(co, 'reason'),
    };
  });

  return {
    capsuleId: pickStr(o, 'capsuleID', 'capsuleId') || capsuleId,
    failedBranch: pickStr(o, 'failedBranch') || failedBranch,
    culpritNodeId: pickStr(o, 'culpritNodeID', 'culpritNodeId'),
    culpritStep: pickNum(o, 'culpritStep'),
    culpritLabel: pickStr(o, 'culpritLabel'),
    summary: pickStr(o, 'summary'),
    searchSteps,
    ablationBlocks,
    minimalPoisonBlockIds:
      minimalPoisonBlockIds.length > 0
        ? minimalPoisonBlockIds
        : ablationBlocks.filter((b) => b.isPoison).map((b) => b.blockId),
    crsScores,
  };
}

export function arrayBufferToBase64(buffer: ArrayBuffer): string {
  const bytes = new Uint8Array(buffer);
  const chunkSize = 0x8000;
  const chunks: string[] = [];
  for (let i = 0; i < bytes.length; i += chunkSize) {
    const sub = bytes.subarray(i, i + chunkSize);
    chunks.push(String.fromCharCode(...sub));
  }
  return btoa(chunks.join(''));
}

class ChronoDAGWasmBridge {
  private initPromise: Promise<void> | null = null;
  private ready = false;
  public lastCallLatencyMs = 0;
  public wasmBinarySizeKB = 0;

  private loadWasmExecScript(): Promise<void> {
    if (typeof window.Go === 'function') {
      return Promise.resolve();
    }
    return new Promise((resolve, reject) => {
      const existing = document.querySelector(
        'script[data-chronodag-wasm-exec="true"]'
      ) as HTMLScriptElement | null;
      if (existing) {
        if (typeof window.Go === 'function') {
          resolve();
          return;
        }
        existing.addEventListener('load', () => resolve(), { once: true });
        existing.addEventListener(
          'error',
          () => reject(new Error('Failed to load ./wasm/wasm_exec.js')),
          { once: true }
        );
        return;
      }

      const script = document.createElement('script');
      script.src = './wasm/wasm_exec.js';
      script.async = true;
      script.dataset.chronodagWasmExec = 'true';
      script.onload = () => {
        if (typeof window.Go === 'function') {
          resolve();
        } else {
          reject(
            new Error('./wasm/wasm_exec.js loaded, but window.Go is undefined')
          );
        }
      };
      script.onerror = () =>
        reject(
          new Error(
            'Unable to fetch ./wasm/wasm_exec.js — verify Go WASM runtime assets in public/wasm/'
          )
        );
      document.head.appendChild(script);
    });
  }

  public async init(): Promise<void> {
    if (this.ready && window.ChronoDAG) return;
    if (this.initPromise) return this.initPromise;

    this.initPromise = (async () => {
      await this.loadWasmExecScript();
      if (!window.Go) {
        throw new Error('Go WASM runtime constructor window.Go not found');
      }

      const go = new window.Go();
      const response = await fetch('./wasm/chronodag.wasm');
      if (!response.ok) {
        throw new Error(
          `Failed to fetch ./wasm/chronodag.wasm (HTTP ${response.status})`
        );
      }

      const wasmBytes = await response.arrayBuffer();
      this.wasmBinarySizeKB = Math.round(wasmBytes.byteLength / 1024);

      const instantiated = await WebAssembly.instantiate(
        wasmBytes,
        go.importObject
      );

      void go.run(instantiated.instance);

      const deadline = performance.now() + 5000;
      while (!window.ChronoDAG) {
        if (performance.now() > deadline) {
          throw new Error(
            'Timed out waiting for Go WASM to register window.ChronoDAG'
          );
        }
        await new Promise((r) => setTimeout(r, 15));
      }
      this.ready = true;
    })();

    try {
      await this.initPromise;
    } catch (err) {
      this.initPromise = null;
      throw err;
    }
  }

  public isReady(): boolean {
    return this.ready && Boolean(window.ChronoDAG);
  }

  private invokeRaw<T>(
    methodName: string,
    fn: (api: ChronoDAGRawWasmAPI) => string
  ): T {
    if (!window.ChronoDAG) {
      throw new Error(
        `WASM bridge not initialized before calling ${methodName}`
      );
    }
    const t0 = performance.now();
    const rawJson = fn(window.ChronoDAG);
    this.lastCallLatencyMs = Number((performance.now() - t0).toFixed(2));

    let parsed: WasmEnvelope<T>;
    try {
      parsed = JSON.parse(rawJson) as WasmEnvelope<T>;
    } catch (e) {
      throw new Error(
        `Invalid JSON returned from WASM ${methodName}: ${(e as Error).message}`
      );
    }

    if (!parsed.ok) {
      throw new Error(
        parsed.error || `WASM ${methodName} failed without error message`
      );
    }
    return parsed.data as T;
  }

  public async loadCapsule(base64Atrace: string): Promise<CapsuleSummary> {
    await this.init();
    const raw = this.invokeRaw<unknown>('loadCapsule', (api) =>
      api.loadCapsule(base64Atrace)
    );
    return normalizeCapsuleSummary(raw);
  }

  public async fetchAndLoadCapsule(url: string): Promise<CapsuleSummary> {
    await this.init();
    const resp = await fetch(url);
    if (!resp.ok) {
      throw new Error(`Failed to fetch capsule ${url} (HTTP ${resp.status})`);
    }
    const buf = await resp.arrayBuffer();
    const b64 = arrayBufferToBase64(buf);
    return this.loadCapsule(b64);
  }

  public async loadLocalFile(file: File): Promise<CapsuleSummary> {
    await this.init();
    const buf = await file.arrayBuffer();
    const b64 = arrayBufferToBase64(buf);
    return this.loadCapsule(b64);
  }

  public async getDAG(capsuleId: string): Promise<DAGTopology> {
    await this.init();
    const raw = this.invokeRaw<unknown>('getDAG', (api) =>
      api.getDAG(capsuleId)
    );
    return normalizeDAG(raw, capsuleId);
  }

  public async diffFS(
    capsuleId: string,
    nodeA: string,
    nodeB: string
  ): Promise<FSDiffEntry[]> {
    await this.init();
    const raw = this.invokeRaw<unknown>('diffFS', (api) =>
      api.diffFS(capsuleId, nodeA, nodeB)
    );
    return normalizeFSDiffList(raw);
  }

  public async analyzeKVCache(
    capsuleId: string,
    branch: string,
    backend: BackendPolicy
  ): Promise<KVCacheAnalysis> {
    await this.init();
    const raw = this.invokeRaw<unknown>('analyzeKVCache', (api) =>
      api.analyzeKVCache(capsuleId, branch, backend)
    );
    return normalizeKVCacheAnalysis(raw, capsuleId, branch, backend);
  }

  public async compileContext(
    capsuleId: string,
    branch: string,
    optLevel: OptLevel,
    backend: BackendPolicy
  ): Promise<ContextCompileResult> {
    await this.init();
    const raw = this.invokeRaw<unknown>('compileContext', (api) =>
      api.compileContext(capsuleId, branch, optLevel, backend)
    );
    return normalizeCompileResult(raw, capsuleId, branch, optLevel, backend);
  }

  public async runCausalBisect(
    capsuleId: string,
    failedBranch: string
  ): Promise<CausalBisectResult> {
    await this.init();
    const raw = this.invokeRaw<unknown>('runCausalBisect', (api) =>
      api.runCausalBisect(capsuleId, failedBranch)
    );
    return normalizeCausalBisect(raw, capsuleId, failedBranch);
  }

  public async forkBranch(
    capsuleId: string,
    fromNodeId: string,
    newBranchName: string,
    mutation: MutationSpec
  ): Promise<DAGTopology> {
    await this.init();
    const mutationJson = JSON.stringify(mutation);
    const raw = this.invokeRaw<unknown>('forkBranch', (api) =>
      api.forkBranch(capsuleId, fromNodeId, newBranchName, mutationJson)
    );
    return normalizeDAG(raw, capsuleId);
  }
}

export const wasmBridge = new ChronoDAGWasmBridge();
