// ChronoDAG Studio 前端核心强类型契约定义
// 与 Go 内核 pkg/schema 及 kv-compiler #7 导出的 7 大 WASM 接口 100% 精确对齐

export type BackendPolicy = 'anthropic' | 'openai' | 'gemini' | 'deepseek' | 'vllm';

export type OptLevel = 'O0' | 'O1' | 'O2' | 'O3';

export type StudioViewId =
  | 'multiverse'
  | 'timetravel'
  | 'kvxray'
  | 'bisect';

export type NodeKind =
  | 'llm_request'
  | 'llm_response'
  | 'tool_call'
  | 'tool_result'
  | 'fs_checkpoint'
  | 'assertion';

export type BranchStatus = 'passed' | 'failed' | 'running';

export type MutationKind =
  | 'prompt_edit'
  | 'tool_override'
  | 'model_switch'
  | 'context_compile';

export interface MutationSpec {
  kind: MutationKind;
  target: string;
  before: string;
  after: string;
  note: string;
}

export interface ToolDef {
  name: string;
  description: string;
  schema?: Record<string, unknown>;
}

export interface ChatMessage {
  role: string;
  content: string;
  toolCallId?: string;
  toolName?: string;
  meta?: Record<string, string>;
}

export interface ToolCall {
  id: string;
  name: string;
  arguments: string;
}

export interface LLMSnapshot {
  provider: string;
  model: string;
  systemPrompt: string;
  tools: ToolDef[];
  messages: ChatMessage[];
  responseText: string;
  toolCalls: ToolCall[];
  inputTokens: number;
  outputTokens: number;
  cachedTokens: number;
  latencyMs: number;
  ttftMs: number;
  costUSD: number;
}

export interface MCPPayload {
  method: string;
  toolName: string;
  params?: Record<string, unknown>;
  result: string;
  error?: string;
  durationMs: number;
}

export interface AssertionResult {
  command: string;
  exitCode: number;
  passed: boolean;
  output: string;
}

export interface ExecutionNode {
  id: string;
  parentId: string;
  branch: string;
  step: number;
  timestamp: string;
  kind: NodeKind;
  label: string;
  fsTreeHash: string;
  llm?: LLMSnapshot;
  mcp?: MCPPayload;
  assertion?: AssertionResult;
  mutation?: MutationSpec;
}

export interface BranchInfo {
  name: string;
  headNodeId: string;
  parentBranch: string;
  forkedFromNodeId: string;
  mutation?: MutationSpec;
  status: BranchStatus;
  summary: string;
}

export interface MerkleFileEntry {
  path: string;
  hash: string;
  size: number;
}

export interface CapsuleSummary {
  id: string;
  name: string;
  description: string;
  version?: string;
  createdAt?: string;
  rootNodeId?: string;
  branches: string[];
  nodeCount: number;
  totalCostUSD: number;
  defaultBranch: string;
}

export interface DAGTopology {
  id: string;
  name: string;
  description: string;
  createdAt?: string;
  rootNodeId: string;
  defaultBranch: string;
  branches: Record<string, BranchInfo>;
  nodes: Record<string, ExecutionNode>;
  fsTrees: Record<string, MerkleFileEntry[]>;
}

export interface FSDiffEntry {
  path: string;
  status: 'added' | 'modified' | 'deleted';
  oldHash: string;
  newHash: string;
  unifiedDiff: string;
  linesAdded: number;
  linesRemoved: number;
}

export type BustRootCause =
  | 'DYNAMIC_TIMESTAMP'
  | 'TOOL_SCHEMA_REORDER'
  | 'MID_HISTORY_EDIT'
  | 'CACHE_EVICTION'
  | 'BELOW_MIN_THRESHOLD'
  | string;

export interface KVPolicyInfo {
  name: string;
  blockSizeTokens: number;
  minPrefixTokens: number;
  maxCachedBlocks: number;
  inputUSDPer1M: number;
  cacheReadUSDPer1M: number;
  cacheWriteUSDPer1M: number;
  prefillTokensPerMs: number;
}

export interface KVBustEvent {
  nodeId: string;
  step: number;
  divergedByteOffset: number;
  divergedTokenIndex: number;
  culpritSection: string;
  rootCause: BustRootCause;
  beforeSnippet: string;
  afterSnippet: string;
  lostTokens: number;
  wastedUSD: number;
  extraTTFTMs: number;
  explanation: string;
}

export interface KVStepMetric {
  nodeId: string;
  step: number;
  label: string;
  totalTokens: number;
  hitTokens: number;
  missTokens: number;
  alignedHitBlocks: number;
  hitRate: number; // 统一归一化为 0~100 百分比
  costUSD: number;
  wastedUSD: number;
  estimatedTTFTMs: number;
  extraTTFTMs: number;
  sectionBreakdown?: {
    systemTokens: number;
    toolTokens: number;
    historyTokens: number;
  };
  bustEvents: KVBustEvent[];
}

export interface KVCacheAnalysis {
  capsuleId: string;
  branch: string;
  backend: BackendPolicy;
  policy?: KVPolicyInfo;
  overallHitRate: number; // 0~100 百分比
  totalHitTokens: number;
  totalMissTokens: number;
  totalTokens: number;
  totalCostUSD: number;
  totalWastedUSD: number;
  totalExtraTTFTMs: number;
  bustCount: number;
  bustCountByCause: Record<string, number>;
  steps: KVStepMetric[];
  allBustEvents: KVBustEvent[];
}

export interface IRNode {
  id: string;
  kind: string; // StaticSystem | ToolSchema | FileRead | FileWrite | ErrorTrace | Reasoning | UserTurn
  step: number;
  messageIndex: number;
  role: string;
  resourceKey: string;
  contentHash: string;
  originalTokens: number;
  compiledTokens: number;
  status: string; // kept | hoisted | eliminated | folded | swapped | ...
  passApplied: string;
  preview: string;
}

export interface IREdge {
  from: string;
  to: string;
  kind: string;
  resource: string;
}

export interface CompilerPassDiff {
  passName: string;
  step: number;
  target: string;
  beforePreview: string;
  afterPreview: string;
  tokensBefore: number;
  tokensAfter: number;
  savedTokens: number;
  reason: string;
}

export interface VirtualPageEntry {
  pageId: string;
  kind: string;
  resourceKey: string;
  summary: string;
  originalTokens: number;
}

export interface ContextCompileResult {
  capsuleId: string;
  branch: string;
  optLevel: OptLevel;
  backend: BackendPolicy;
  beforeTokens: number;
  afterTokens: number;
  savedTokens: number;
  reductionPct: number; // 0~100
  beforeCacheHitRate: number; // 0~100
  afterCacheHitRate: number; // 0~100
  beforeCostUSD: number;
  afterCostUSD: number;
  savedCostUSD: number;
  savingsPct: number; // 0~100
  beforeTTFTMs: number;
  afterTTFTMs: number;
  ttftSpeedup: number;
  passesApplied: string[];
  diffs: CompilerPassDiff[];
  originalSystemPrompt: string;
  compiledSystemPrompt: string;
  originalTools: ToolDef[];
  compiledTools: ToolDef[];
  rawMessages: ChatMessage[];
  compiledMessages: ChatMessage[];
  irNodes: IRNode[];
  irEdges: IREdge[];
  pageDirectory: VirtualPageEntry[];
}

export interface BisectSearchStep {
  iteration: number;
  low: number;
  mid: number;
  high: number;
  testedNodeId: string;
  passed: boolean;
  verdict: 'passed' | 'failed';
  reason: string;
}

export interface AblationBlockEntry {
  blockId: string;
  kind: string;
  sourceStep: number;
  tokens: number;
  isPoison: boolean;
  impactScore: number;
  preview: string;
}

export interface CRSScoreEntry {
  nodeId: string;
  step: number;
  kind: string;
  label: string;
  score: number; // 0..1
  reason: string;
}

export interface CausalBisectResult {
  capsuleId: string;
  failedBranch: string;
  culpritNodeId: string;
  culpritStep: number;
  culpritLabel: string;
  summary: string;
  searchSteps: BisectSearchStep[];
  ablationBlocks: AblationBlockEntry[];
  minimalPoisonBlockIds: string[];
  crsScores: CRSScoreEntry[];
}

export interface BuiltinCapsuleMeta {
  slug: string;
  title: string;
  tag: string;
  path: string;
  accent: 'crimson' | 'amber' | 'cyan';
}
