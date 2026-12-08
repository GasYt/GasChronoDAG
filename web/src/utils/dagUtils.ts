// ChronoDAG 多元宇宙 DAG 拓扑布局与分支祖先链计算工具

import type {
  BranchInfo,
  DAGTopology,
  ExecutionNode,
  NodeKind,
} from '../types/chronodag';

export const LANE_COLORS = [
  '#00E5FF', // Cyan (Primary / main)
  '#10B981', // Emerald (Fix / Passed universe)
  '#FFB020', // Amber (Experimental fork)
  '#A855F7', // Violet (Compiler / Counterfactual fork)
  '#FF4D6A', // Crimson (Regression / Incident)
  '#38BDF8', // Sky
];

export function getBranchColor(
  branch: BranchInfo | undefined,
  laneIndex: number
): string {
  if (!branch) return LANE_COLORS[laneIndex % LANE_COLORS.length];
  if (laneIndex === 0) return '#00E5FF';
  if (branch.status === 'passed') return '#10B981';
  if (branch.status === 'failed') return '#FF4D6A';
  return LANE_COLORS[laneIndex % LANE_COLORS.length];
}

export function getNodeKindMeta(kind: NodeKind): {
  short: string;
  label: string;
  color: string;
  bg: string;
} {
  switch (kind) {
    case 'llm_request':
      return {
        short: 'REQ',
        label: 'LLM Request',
        color: '#00E5FF',
        bg: 'rgba(0, 229, 255, 0.14)',
      };
    case 'llm_response':
      return {
        short: 'RES',
        label: 'LLM Response',
        color: '#38BDF8',
        bg: 'rgba(56, 189, 248, 0.14)',
      };
    case 'tool_call':
      return {
        short: 'MCP',
        label: 'MCP Tool Call',
        color: '#FFB020',
        bg: 'rgba(255, 176, 32, 0.14)',
      };
    case 'tool_result':
      return {
        short: 'OUT',
        label: 'Tool Result',
        color: '#A855F7',
        bg: 'rgba(168, 85, 247, 0.14)',
      };
    case 'fs_checkpoint':
      return {
        short: 'FS',
        label: 'Merkle FS Snapshot',
        color: '#10B981',
        bg: 'rgba(16, 185, 129, 0.14)',
      };
    case 'assertion':
      return {
        short: 'CHK',
        label: 'Assertion Gate',
        color: '#FF4D6A',
        bg: 'rgba(255, 77, 106, 0.16)',
      };
    default:
      return {
        short: 'STP',
        label: String(kind),
        color: '#94A3B8',
        bg: 'rgba(148, 163, 184, 0.14)',
      };
  }
}

// 从分支 Head 沿 parentId 回溯至根节点，还原该平行宇宙的完整因果时间线（含共享前缀节点）
export function getBranchTimeline(
  dag: DAGTopology | null,
  branchName: string
): ExecutionNode[] {
  if (!dag) return [];
  const branch = dag.branches[branchName];
  if (!branch) {
    return Object.values(dag.nodes)
      .filter((n) => n.branch === branchName)
      .sort((a, b) => a.step - b.step);
  }

  const chain: ExecutionNode[] = [];
  const visited = new Set<string>();
  let curId = branch.headNodeId;

  while (curId && dag.nodes[curId] && !visited.has(curId)) {
    visited.add(curId);
    const node = dag.nodes[curId];
    chain.push(node);
    curId = node.parentId;
  }

  if (chain.length > 0) {
    return chain.reverse();
  }

  // 兜底：按 branch 属性过滤并按 step 排序
  return Object.values(dag.nodes)
    .filter((n) => n.branch === branchName)
    .sort((a, b) => a.step - b.step);
}

// 获取排序后的分支名称列表（defaultBranch 置顶，其余按父子拓扑顺序排列）
export function getOrderedBranches(dag: DAGTopology | null): BranchInfo[] {
  if (!dag) return [];
  const list = Object.values(dag.branches);
  return list.sort((a, b) => {
    if (a.name === dag.defaultBranch) return -1;
    if (b.name === dag.defaultBranch) return 1;
    return a.name.localeCompare(b.name);
  });
}

export interface LayoutNode {
  node: ExecutionNode;
  lane: number;
  col: number;
  x: number;
  y: number;
  color: string;
  isBranchHead: boolean;
  isForkOrigin: boolean;
}

export interface LayoutEdge {
  id: string;
  fromId: string;
  toId: string;
  x1: number;
  y1: number;
  x2: number;
  y2: number;
  isForkEdge: boolean;
  color: string;
  targetBranch: string;
}

export interface MultiverseLayout {
  lanes: Array<{
    branch: BranchInfo;
    lane: number;
    y: number;
    color: string;
    exclusiveCount: number;
  }>;
  nodes: LayoutNode[];
  nodeById: Record<string, LayoutNode>;
  edges: LayoutEdge[];
  width: number;
  height: number;
}

export function computeMultiverseLayout(dag: DAGTopology | null): MultiverseLayout {
  if (!dag || Object.keys(dag.nodes).length === 0) {
    return {
      lanes: [],
      nodes: [],
      nodeById: {},
      edges: [],
      width: 900,
      height: 280,
    };
  }

  const orderedBranches = getOrderedBranches(dag);
  const branchLaneMap: Record<string, number> = {};
  orderedBranches.forEach((b, idx) => {
    branchLaneMap[b.name] = idx;
  });

  // 为未知分支补齐轨道
  let nextLane = orderedBranches.length;
  for (const n of Object.values(dag.nodes)) {
    if (branchLaneMap[n.branch] === undefined) {
      branchLaneMap[n.branch] = nextLane++;
    }
  }

  const forkOrigins = new Set<string>();
  const headNodes = new Set<string>();
  for (const b of orderedBranches) {
    if (b.forkedFromNodeId) forkOrigins.add(b.forkedFromNodeId);
    if (b.headNodeId) headNodes.add(b.headNodeId);
  }

  // 计算每个节点的拓扑深度作为列坐标（优先参考 node.step，冲突时按深度递增）
  const depthMemo: Record<string, number> = {};
  const getDepth = (id: string, guard = new Set<string>()): number => {
    if (depthMemo[id] !== undefined) return depthMemo[id];
    const node = dag.nodes[id];
    if (!node) return 0;
    if (!node.parentId || !dag.nodes[node.parentId] || guard.has(id)) {
      depthMemo[id] = Math.max(0, (node.step || 1) - 1);
      return depthMemo[id];
    }
    guard.add(id);
    const parentDepth = getDepth(node.parentId, guard);
    const stepCol = node.step > 0 ? node.step - 1 : parentDepth + 1;
    depthMemo[id] = Math.max(parentDepth + 1, stepCol);
    return depthMemo[id];
  };

  for (const id of Object.keys(dag.nodes)) {
    getDepth(id);
  }

  const LEFT_PAD = 232;
  const TOP_PAD = 62;
  const COL_GAP = 86;
  const LANE_GAP = 92;

  const lanes = orderedBranches.map((b, idx) => {
    const exclusiveCount = Object.values(dag.nodes).filter(
      (n) => n.branch === b.name
    ).length;
    return {
      branch: b,
      lane: idx,
      y: TOP_PAD + idx * LANE_GAP,
      color: getBranchColor(b, idx),
      exclusiveCount,
    };
  });

  const layoutNodes: LayoutNode[] = [];
  const nodeById: Record<string, LayoutNode> = {};
  let maxCol = 0;

  // 同一轨道同一列若出现并列节点，自动微移避免重叠
  const occupied = new Set<string>();

  const sortedNodes = Object.values(dag.nodes).sort((a, b) => {
    const la = branchLaneMap[a.branch] ?? 0;
    const lb = branchLaneMap[b.branch] ?? 0;
    if (la !== lb) return la - lb;
    return (depthMemo[a.id] ?? 0) - (depthMemo[b.id] ?? 0);
  });

  for (const node of sortedNodes) {
    const lane = branchLaneMap[node.branch] ?? 0;
    let col = depthMemo[node.id] ?? 0;
    while (occupied.has(`${lane}:${col}`)) {
      col += 1;
    }
    occupied.add(`${lane}:${col}`);
    if (col > maxCol) maxCol = col;

    const branchObj = dag.branches[node.branch];
    const color = getBranchColor(branchObj, lane);
    const ln: LayoutNode = {
      node,
      lane,
      col,
      x: LEFT_PAD + col * COL_GAP,
      y: TOP_PAD + lane * LANE_GAP,
      color,
      isBranchHead: headNodes.has(node.id),
      isForkOrigin: forkOrigins.has(node.id),
    };
    layoutNodes.push(ln);
    nodeById[node.id] = ln;
  }

  const edges: LayoutEdge[] = [];
  for (const ln of layoutNodes) {
    const pid = ln.node.parentId;
    if (!pid || !nodeById[pid]) continue;
    const parentLn = nodeById[pid];
    const isForkEdge = parentLn.lane !== ln.lane;
    edges.push({
      id: `${pid}->${ln.node.id}`,
      fromId: pid,
      toId: ln.node.id,
      x1: parentLn.x,
      y1: parentLn.y,
      x2: ln.x,
      y2: ln.y,
      isForkEdge,
      color: ln.color,
      targetBranch: ln.node.branch,
    });
  }

  const width = Math.max(960, LEFT_PAD + (maxCol + 2) * COL_GAP);
  const height = Math.max(260, TOP_PAD * 2 + Math.max(1, lanes.length - 1) * LANE_GAP + 40);

  return {
    lanes,
    nodes: layoutNodes,
    nodeById,
    edges,
    width,
    height,
  };
}

export interface DualUniverseComparison {
  branchA: string;
  branchB: string;
  lcaNode: ExecutionNode | null;
  sharedSteps: number;
  onlyA: ExecutionNode[];
  onlyB: ExecutionNode[];
  metricsA: {
    steps: number;
    inputTokens: number;
    outputTokens: number;
    costUSD: number;
    latencyMs: number;
  };
  metricsB: {
    steps: number;
    inputTokens: number;
    outputTokens: number;
    costUSD: number;
    latencyMs: number;
  };
}

export function computeBranchComparison(
  dag: DAGTopology | null,
  branchA: string,
  branchB: string
): DualUniverseComparison | null {
  if (!dag || !dag.branches[branchA] || !dag.branches[branchB]) return null;
  const lineA = getBranchTimeline(dag, branchA);
  const lineB = getBranchTimeline(dag, branchB);

  const setA = new Set(lineA.map((n) => n.id));
  const setB = new Set(lineB.map((n) => n.id));

  let lcaNode: ExecutionNode | null = null;
  let sharedSteps = 0;
  for (const n of lineA) {
    if (setB.has(n.id)) {
      lcaNode = n;
      sharedSteps += 1;
    }
  }

  const onlyA = lineA.filter((n) => !setB.has(n.id));
  const onlyB = lineB.filter((n) => !setA.has(n.id));

  const summarize = (nodes: ExecutionNode[]) =>
    nodes.reduce(
      (acc, n) => {
        acc.steps += 1;
        if (n.llm) {
          acc.inputTokens += n.llm.inputTokens;
          acc.outputTokens += n.llm.outputTokens;
          acc.costUSD += n.llm.costUSD;
          acc.latencyMs += n.llm.latencyMs;
        }
        if (n.mcp) {
          acc.latencyMs += n.mcp.durationMs;
        }
        return acc;
      },
      { steps: 0, inputTokens: 0, outputTokens: 0, costUSD: 0, latencyMs: 0 }
    );

  return {
    branchA,
    branchB,
    lcaNode,
    sharedSteps,
    onlyA,
    onlyB,
    metricsA: summarize(lineA),
    metricsB: summarize(lineB),
  };
}

export function formatUSD(val: number): string {
  if (!Number.isFinite(val)) return '$0.0000';
  if (val >= 1) return `$${val.toFixed(3)}`;
  return `$${val.toFixed(4)}`;
}

export function formatTokens(val: number): string {
  if (!Number.isFinite(val)) return '0';
  if (val >= 1_000_000) return `${(val / 1_000_000).toFixed(2)}M`;
  if (val >= 10_000) return `${(val / 1_000).toFixed(1)}k`;
  return Math.round(val).toLocaleString('en-US');
}

export function shortHash(hash: string, len = 10): string {
  if (!hash) return '—';
  return hash.slice(0, len);
}
