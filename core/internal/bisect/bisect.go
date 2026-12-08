// Package bisect 实现 ChronoDAG 两阶段因果二分故障定位引擎：
//  1. Stage 1 — Temporal Binary Search: 在执行时间轴上以 O(log2 N) 步收敛定位首个致错状态转换节点；
//  2. Stage 2 — Context Delta Debugging (Zeller ddmin): 在上下文块集合上执行分治消融，剥离 1-minimal 最小致毒上下文子集；
//  3. Stage 3 — Causal Responsibility Score (CRS): 融合时间收敛中心度、ddmin 毒块溯源与平行宇宙反事实证据输出全局责任排名。
//
// 本包保持零 os/exec 强依赖以确保 GOOS=js GOARCH=wasm 纯净编译；CLI 侧可通过 Options.NodeOracle 注入磁盘回滚外部命令断言。
package bisect

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/chronodag/chronodag/internal/cas"
	"github.com/chronodag/chronodag/internal/dag"
	"github.com/chronodag/chronodag/internal/merkle"
	"github.com/chronodag/chronodag/pkg/schema"
)

var (
	ErrNilCapsule      = errors.New("bisect: capsule is nil")
	ErrEmptyTimeline   = errors.New("bisect: branch timeline is empty")
	ErrNoFailureSignal = errors.New("bisect: target branch did not fail under oracle")
)

// SearchStep 记录时间轴二分搜索每一轮的区间收敛轨迹。
type SearchStep struct {
	Iteration    int    `json:"iteration"`
	LowStep      int    `json:"lowStep"`
	MidStep      int    `json:"midStep"`
	HighStep     int    `json:"highStep"`
	TestedNodeID string `json:"testedNodeID"`
	Passed       bool   `json:"passed"`
	Reason       string `json:"reason"`
}

// AblationBlock 表示参与 Context Delta Debugging (ddmin) 消融实验的单个语义上下文块。
type AblationBlock struct {
	BlockID     string  `json:"blockID"`
	Kind        string  `json:"kind"`
	SourceStep  int     `json:"sourceStep"`
	Tokens      int     `json:"tokens"`
	IsPoison    bool    `json:"isPoison"`
	ImpactScore float64 `json:"impactScore"`
	Preview     string  `json:"preview"`

	rawContent string
	sourceNode string
}

// CRSScore 表示时间线上单个执行节点的因果责任评分（Causal Responsibility Score, 0~1）。
type CRSScore struct {
	NodeID string  `json:"nodeID"`
	Step   int     `json:"step"`
	Label  string  `json:"label"`
	Kind   string  `json:"kind"`
	Score  float64 `json:"score"`
	Reason string  `json:"reason"`
}

// Report 承载两阶段因果二分定位的完整输出（字段与 WASM runCausalBisect JSON 契约严格对齐）。
type Report struct {
	CapsuleID           string          `json:"capsuleID"`
	FailedBranch        string          `json:"failedBranch"`
	CulpritNodeID       string          `json:"culpritNodeID"`
	CulpritStep         int             `json:"culpritStep"`
	CulpritLabel        string          `json:"culpritLabel"`
	Summary             string          `json:"summary"`
	SearchSteps         []SearchStep    `json:"searchSteps"`
	ContextAblation     []AblationBlock `json:"contextAblation"`
	MinimalPoisonBlocks []string        `json:"minimalPoisonBlocks"`
	CRSScores           []CRSScore      `json:"crsScores"`
}

// NodeOracleFunc 评估给定分支时间线在索引 idx（0-based）处的工作区/上下文状态是否通过健康断言。
type NodeOracleFunc func(timeline []*schema.ExecutionNode, idx int) (passed bool, reason string, err error)

// ContextPoisonFunc 判断给定上下文块子集是否仍足以诱发致错决策（返回 true 表示失败/中毒依然重现）。
type ContextPoisonFunc func(subset []AblationBlock) bool

// Options 配置因果二分引擎的可选外部断言谓词；为 nil 时自动使用离线确定性因果仿真判定器。
type Options struct {
	NodeOracle    NodeOracleFunc
	ContextOracle ContextPoisonFunc
}

// DDMin 实现 Andreas Zeller 经典的 Delta Debugging 泛型最小化算法（ddmin, IEEE TSE 2002）。
// 输入全集 items 与失败重现谓词 testFail（当子集仍触发故障时返回 true），
// 返回满足 1-minimal 性质的最小致错子集（移除其中任意单元素均使故障消失）。
func DDMin[T any](items []T, testFail func([]T) bool) []T {
	if len(items) == 0 {
		return nil
	}
	if !testFail(items) {
		return nil
	}
	if len(items) == 1 {
		out := make([]T, 1)
		copy(out, items)
		return out
	}

	cur := make([]T, len(items))
	copy(cur, items)
	n := 2

	for len(cur) >= 2 {
		if n > len(cur) {
			n = len(cur)
		}
		subsets, complements := splitPartitions(cur, n)
		progressed := false

		// Case 1: Reduce to subset — 若某个分片单独即可重现故障，直接收敛至该分片
		for i := 0; i < len(subsets); i++ {
			if len(subsets[i]) > 0 && testFail(subsets[i]) {
				cur = subsets[i]
				n = 2
				progressed = true
				break
			}
		}
		if progressed {
			continue
		}

		// Case 2: Reduce to complement — 若剔除某分片后的补集仍重现故障，则剔除该无关分片
		for i := 0; i < len(complements); i++ {
			if len(complements[i]) > 0 && testFail(complements[i]) {
				cur = complements[i]
				if n > 2 {
					n--
				}
				progressed = true
				break
			}
		}
		if progressed {
			continue
		}

		// Case 3: Increase granularity — 细化分区粒度直至单元素级别
		if n >= len(cur) {
			break
		}
		n *= 2
		if n > len(cur) {
			n = len(cur)
		}
	}

	return cur
}

func splitPartitions[T any](items []T, n int) (subsets [][]T, complements [][]T) {
	total := len(items)
	subsets = make([][]T, 0, n)
	complements = make([][]T, 0, n)

	for i := 0; i < n; i++ {
		start := (i * total) / n
		end := ((i + 1) * total) / n
		if start >= end {
			continue
		}
		sub := make([]T, end-start)
		copy(sub, items[start:end])

		comp := make([]T, 0, total-(end-start))
		comp = append(comp, items[:start]...)
		comp = append(comp, items[end:]...)

		subsets = append(subsets, sub)
		complements = append(complements, comp)
	}
	return subsets, complements
}

// Run 在指定胶囊与失败分支上执行完整两阶段因果二分（Temporal Binary Search + Context ddmin + CRS）。
func Run(c *schema.Capsule, failedBranch string, opts *Options) (*Report, error) {
	if c == nil {
		return nil, ErrNilCapsule
	}
	if failedBranch == "" {
		failedBranch = selectDefaultFailedBranch(c)
	}
	timeline, err := dag.Timeline(c, failedBranch)
	if err != nil {
		return nil, err
	}
	if len(timeline) == 0 {
		return nil, ErrEmptyTimeline
	}

	var oracle NodeOracleFunc
	var offlineSignals []nodeFaultEvidence
	if opts != nil && opts.NodeOracle != nil {
		oracle = opts.NodeOracle
		offlineSignals = analyzeTrajectoryEvidence(c, failedBranch, timeline)
	} else {
		var transitionIdx int
		offlineSignals, transitionIdx = buildOfflineTransitionOracle(c, failedBranch, timeline)
		oracle = func(tl []*schema.ExecutionNode, idx int) (bool, string, error) {
			n := tl[idx]
			if idx < transitionIdx {
				return true, fmt.Sprintf("Step %d (%s): invariant holds, workspace & context clean prior to fault injection", n.Step, n.Label), nil
			}
			reason := offlineSignals[idx].reason
			if idx > transitionIdx {
				reason = fmt.Sprintf("Step %d (%s): downstream state poisoned by root fault introduced at step %d", n.Step, n.Label, tl[transitionIdx].Step)
			}
			return false, reason, nil
		}
	}

	// Stage 1: Temporal Binary Search — O(log2 N)
	low := 0
	high := len(timeline) - 1
	culpritIdx := high
	var searchSteps []SearchStep
	iter := 0

	for low <= high {
		iter++
		mid := low + (high-low)/2
		passed, reason, err := oracle(timeline, mid)
		if err != nil {
			return nil, err
		}
		searchSteps = append(searchSteps, SearchStep{
			Iteration:    iter,
			LowStep:      timeline[low].Step,
			MidStep:      timeline[mid].Step,
			HighStep:     timeline[high].Step,
			TestedNodeID: timeline[mid].ID,
			Passed:       passed,
			Reason:       reason,
		})
		if passed {
			low = mid + 1
		} else {
			culpritIdx = mid
			high = mid - 1
		}
	}

	culpritNode := timeline[culpritIdx]

	// Stage 2: Context Delta Debugging (ddmin)
	blocks := extractAblationBlocks(c, timeline, culpritIdx)
	var contextPoison ContextPoisonFunc
	if opts != nil && opts.ContextOracle != nil {
		contextPoison = opts.ContextOracle
	} else {
		contextPoison = buildOfflineContextPoisonOracle(c, failedBranch, timeline, culpritIdx, blocks)
	}

	poisonSubset := DDMin(blocks, contextPoison)
	poisonIDSet := make(map[string]bool, len(poisonSubset))
	poisonStepSet := make(map[int]bool, len(poisonSubset))
	minimalIDs := make([]string, 0, len(poisonSubset))
	for _, b := range poisonSubset {
		poisonIDSet[b.BlockID] = true
		poisonStepSet[b.SourceStep] = true
		minimalIDs = append(minimalIDs, b.BlockID)
	}

	for i := range blocks {
		if poisonIDSet[blocks[i].BlockID] {
			blocks[i].IsPoison = true
			blocks[i].ImpactScore = computePoisonImpact(&blocks[i], culpritNode.Step, len(poisonSubset))
		} else {
			blocks[i].ImpactScore = computeBenignImpact(&blocks[i], culpritNode.Step)
		}
	}

	// Stage 3: Causal Responsibility Score (CRS)
	crsScores := computeCRSRanking(timeline, culpritIdx, offlineSignals, poisonStepSet)

	summary := fmt.Sprintf(
		"Converged in %d binary probes (O(log2 %d)): pinpointed Step %d [%s] (%s) with %d minimal poison context block(s).",
		len(searchSteps), len(timeline), culpritNode.Step, culpritNode.ID, culpritNode.Label, len(minimalIDs),
	)

	return &Report{
		CapsuleID:           c.ID,
		FailedBranch:        failedBranch,
		CulpritNodeID:       culpritNode.ID,
		CulpritStep:         culpritNode.Step,
		CulpritLabel:        culpritNode.Label,
		Summary:             summary,
		SearchSteps:         searchSteps,
		ContextAblation:     blocks,
		MinimalPoisonBlocks: minimalIDs,
		CRSScores:           crsScores,
	}, nil
}

func selectDefaultFailedBranch(c *schema.Capsule) string {
	if def, ok := c.Branches[c.DefaultBranch]; ok && def.Status == schema.BranchStatusFailed {
		return def.Name
	}
	names := make([]string, 0, len(c.Branches))
	for name := range c.Branches {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if c.Branches[name].Status == schema.BranchStatusFailed {
			return name
		}
	}
	return c.DefaultBranch
}

type nodeFaultEvidence struct {
	weight float64
	reason string
}

func analyzeTrajectoryEvidence(c *schema.Capsule, failedBranch string, timeline []*schema.ExecutionNode) []nodeFaultEvidence {
	ev := make([]nodeFaultEvidence, len(timeline))

	// 1. 收集所有通过测试的平行修复宇宙（反事实金标准锚点）
	type forkClue struct {
		forkNodeID string
		mutation   *schema.MutationSpec
		branchName string
	}
	var passedForks []forkClue
	for name, br := range c.Branches {
		if name == failedBranch || br == nil || br.Status != schema.BranchStatusPassed {
			continue
		}
		if br.ForkedFromNodeID != "" {
			passedForks = append(passedForks, forkClue{
				forkNodeID: br.ForkedFromNodeID,
				mutation:   br.Mutation,
				branchName: name,
			})
		}
	}

	// 2. 提取末端失败断言中的关键故障词元
	var failOutputLower string
	for i := len(timeline) - 1; i >= 0; i-- {
		if timeline[i].Assertion != nil && !timeline[i].Assertion.Passed {
			failOutputLower = strings.ToLower(timeline[i].Assertion.Output)
			break
		}
	}

	var store cas.Store
	if len(c.Blobs) > 0 {
		if ms, err := cas.NewMemoryStoreFromBlobs(c.Blobs, false); err == nil {
			store = ms
		}
	}

	seenDynamicBust := false
	seenLoopError := false
	prevTree := ""

	for i, n := range timeline {
		var score float64
		var reasons []string

		// 检查显式节点元数据标记（如胶囊生成器或编译器标记的因果线索）
		if n.LLM != nil {
			for _, m := range n.LLM.Messages {
				if m.Meta != nil && m.Meta["causal_root"] == "true" {
					score += 9.5
					reasons = append(reasons, "explicit causal root context injection detected")
				}
			}
		}

		// 反事实平行宇宙证据：检查 passed 修复分支的分叉位置及 Mutation.Before 针对的目标内容
		for _, pf := range passedForks {
			nodePayload := collectNodeSearchText(n)
			if pf.mutation != nil && pf.mutation.Before != "" && strings.Contains(nodePayload, pf.mutation.Before) {
				// 首次引入被修复分支精准替换的毒内容
				alreadyPresentBefore := false
				if i > 0 && strings.Contains(collectNodeSearchText(timeline[i-1]), pf.mutation.Before) {
					alreadyPresentBefore = true
				}
				if !alreadyPresentBefore {
					score += 10.0
					reasons = append(reasons, fmt.Sprintf("first introduced poisoned artifact %q eliminated by passing branch %q", truncateText(pf.mutation.Before, 40), pf.branchName))
				}
			}
			if pf.forkNodeID == n.ID {
				// 若从当前节点直接分叉修复且当前节点自身即是读取/产生污染的节点
				score += 6.5
				reasons = append(reasons, fmt.Sprintf("counterfactual remediation branch %q forked directly at this decision boundary", pf.branchName))
			} else if i > 0 && pf.forkNodeID == timeline[i-1].ID {
				// 从前一步分叉绕过了当前步的操作，说明当前步正是导致主分支坠入失败的错误分支操作
				score += 7.5
				reasons = append(reasons, fmt.Sprintf("passing branch %q diverged immediately prior to step %d to avoid this faulty action", pf.branchName, n.Step))
			}
		}

		// 检查 MCP 错误或高风险陈旧配置注入
		if n.MCP != nil {
			if n.MCP.Error != "" && !seenLoopError {
				seenLoopError = true
				score += 4.2
				reasons = append(reasons, fmt.Sprintf("first MCP tool error in %s: %s", n.MCP.ToolName, truncateText(n.MCP.Error, 48)))
			}
			resLower := strings.ToLower(n.MCP.Result)
			if strings.Contains(resLower, "legacy") || strings.Contains(resLower, "deprecated") || strings.Contains(resLower, "stale") {
				score += 5.0
				reasons = append(reasons, fmt.Sprintf("MCP tool %s ingested stale/legacy configuration payload", n.MCP.ToolName))
			}
		}

		// 检查 KV 缓存击穿根因首次出现（动态时间戳或工具 Schema 乱序）
		if n.LLM != nil && !seenDynamicBust {
			sysLower := strings.ToLower(n.LLM.SystemPrompt)
			if i > 0 && timeline[i-1].LLM != nil && timeline[i-1].LLM.SystemPrompt != "" &&
				n.LLM.SystemPrompt != timeline[i-1].LLM.SystemPrompt &&
				(strings.Contains(sysLower, "timestamp") || strings.Contains(sysLower, "current_time") || strings.Contains(sysLower, "utc") || strings.Contains(sysLower, "request_id")) {
				seenDynamicBust = true
				score += 4.8
				reasons = append(reasons, "first prefix cache invalidation caused by dynamic system prompt mutation")
			}
		}

		// 检查 Merkle 文件树突变与失败断言输出的关联
		if n.FSTreeHash != "" && n.FSTreeHash != prevTree {
			if store != nil && prevTree != "" {
				if diffs, err := merkle.DiffTrees(store, prevTree, n.FSTreeHash); err == nil && len(diffs) > 0 {
					score += 2.2
					changedPaths := make([]string, 0, len(diffs))
					for _, d := range diffs {
						changedPaths = append(changedPaths, d.Path)
						base := strings.ToLower(d.Path)
						if failOutputLower != "" && strings.Contains(failOutputLower, base) {
							score += 2.8
						}
					}
					reasons = append(reasons, fmt.Sprintf("mutated workspace Merkle tree (%s)", strings.Join(changedPaths, ", ")))
				}
			}
			prevTree = n.FSTreeHash
		}

		// 检查显式失败断言
		if n.Assertion != nil && !n.Assertion.Passed {
			if !seenLoopError {
				seenLoopError = true
				score += 4.5
				reasons = append(reasons, fmt.Sprintf("first failing assertion (%s, exit=%d)", n.Assertion.Command, n.Assertion.ExitCode))
			} else {
				score += 1.5
				reasons = append(reasons, fmt.Sprintf("terminal assertion failure (%s)", n.Assertion.Command))
			}
		}

		reasonText := fmt.Sprintf("Step %d (%s): fault transition candidate", n.Step, n.Label)
		if len(reasons) > 0 {
			reasonText = fmt.Sprintf("Step %d (%s): %s", n.Step, n.Label, strings.Join(reasons, "; "))
		}
		ev[i] = nodeFaultEvidence{
			weight: score,
			reason: reasonText,
		}
	}
	return ev
}

func buildOfflineTransitionOracle(c *schema.Capsule, failedBranch string, timeline []*schema.ExecutionNode) ([]nodeFaultEvidence, int) {
	ev := analyzeTrajectoryEvidence(c, failedBranch, timeline)

	// 若中间存在显式通过断言，致错转换必然发生在最后一个中间通过断言之后；
	// 若中间存在显式失败断言，致错转换必然发生在该首个失败断言或更早。
	minIdx := 0
	maxIdx := len(timeline) - 1
	for i, n := range timeline {
		if n.Assertion != nil {
			if n.Assertion.Passed && i+1 < len(timeline) {
				minIdx = i + 1
			} else if !n.Assertion.Passed {
				maxIdx = i
				break
			}
		}
	}
	if minIdx > maxIdx {
		minIdx = 0
		maxIdx = len(timeline) - 1
	}

	bestIdx := maxIdx
	bestWeight := -1.0
	for i := minIdx; i <= maxIdx; i++ {
		if ev[i].weight > bestWeight {
			bestWeight = ev[i].weight
			bestIdx = i
		}
	}
	return ev, bestIdx
}

func collectNodeSearchText(n *schema.ExecutionNode) string {
	if n == nil {
		return ""
	}
	var sb strings.Builder
	sb.WriteString(n.Label)
	sb.WriteByte('\n')
	if n.MCP != nil {
		sb.WriteString(n.MCP.ToolName)
		sb.WriteByte('\n')
		sb.WriteString(n.MCP.Result)
		sb.WriteByte('\n')
		sb.WriteString(n.MCP.Error)
		sb.WriteByte('\n')
	}
	if n.LLM != nil {
		sb.WriteString(n.LLM.SystemPrompt)
		sb.WriteByte('\n')
		sb.WriteString(n.LLM.ResponseText)
		sb.WriteByte('\n')
		// 仅检查当前步新增的尾部消息（避免把后续所有步都当成首次出现）
		if len(n.LLM.Messages) > 0 {
			last := n.LLM.Messages[len(n.LLM.Messages)-1]
			sb.WriteString(last.Content)
			sb.WriteByte('\n')
		}
		for _, tc := range n.LLM.ToolCalls {
			sb.WriteString(tc.Name)
			sb.WriteByte(':')
			sb.WriteString(tc.Arguments)
			sb.WriteByte('\n')
		}
	}
	if n.Assertion != nil {
		sb.WriteString(n.Assertion.Output)
	}
	return sb.String()
}

func extractAblationBlocks(c *schema.Capsule, timeline []*schema.ExecutionNode, culpritIdx int) []AblationBlock {
	var blocks []AblationBlock
	seenHashes := make(map[string]bool)

	addBlock := func(id, kind string, step int, nodeID, content string) {
		trimmed := strings.TrimSpace(content)
		if trimmed == "" {
			return
		}
		dedupKey := fmt.Sprintf("%s:%d:%s", kind, step, cas.HashBytes([]byte(trimmed))[:12])
		if seenHashes[dedupKey] {
			return
		}
		seenHashes[dedupKey] = true
		tokens := estimateBlockTokens(trimmed)
		blocks = append(blocks, AblationBlock{
			BlockID:    id,
			Kind:       kind,
			SourceStep: step,
			Tokens:     tokens,
			Preview:    truncateText(strings.ReplaceAll(trimmed, "\n", " "), 96),
			rawContent: trimmed,
			sourceNode: nodeID,
		})
	}

	// 1. 提取首个含 LLM 快照节点的 SystemPrompt 与 ToolSchemas 作为前缀基线块
	for _, n := range timeline {
		if n.LLM != nil {
			if n.LLM.SystemPrompt != "" {
				addBlock(fmt.Sprintf("blk-sys-s%d", n.Step), "system_prompt", n.Step, n.ID, n.LLM.SystemPrompt)
			}
			if len(n.LLM.Tools) > 0 {
				names := make([]string, 0, len(n.LLM.Tools))
				for _, t := range n.LLM.Tools {
					names = append(names, t.Name)
				}
				addBlock(fmt.Sprintf("blk-tools-s%d", n.Step), "tool_schema", n.Step, n.ID, "Tools: "+strings.Join(names, ", "))
			}
			break
		}
	}

	// 2. 围绕整条时间线（重点覆盖 culpritIdx 邻域及关键 MCP / 工具输出 / 代码快照 / 错误栈）提取候选消融块
	for i, n := range timeline {
		// 控制消融面板在高信噪比规模：采集 culprit 邻域 [culprit-3 .. culprit+3]、首尾关键步及所有 MCP/Assertion 步
		nearCulprit := i >= culpritIdx-3 && i <= culpritIdx+3
		isMilestone := i == 0 || i == len(timeline)-1 || i%4 == 0 || n.Assertion != nil
		if !nearCulprit && !isMilestone {
			continue
		}

		if n.MCP != nil && (n.MCP.Result != "" || n.MCP.Error != "") {
			payload := n.MCP.Result
			kind := "tool_result"
			if n.MCP.Error != "" {
				payload = n.MCP.Error
				kind = "error_trace"
			}
			addBlock(fmt.Sprintf("blk-mcp-s%d", n.Step), kind, n.Step, n.ID, fmt.Sprintf("[%s] %s", n.MCP.ToolName, payload))
			continue
		}

		if n.LLM != nil {
			// 若与前一步相比 SystemPrompt 动态漂移，单独提取为动态前缀污染块
			if i > 0 && timeline[i-1].LLM != nil && n.LLM.SystemPrompt != "" && n.LLM.SystemPrompt != timeline[i-1].LLM.SystemPrompt {
				addBlock(fmt.Sprintf("blk-sysdrift-s%d", n.Step), "dynamic_system_prefix", n.Step, n.ID, n.LLM.SystemPrompt)
			}
			if len(n.LLM.Messages) > 0 {
				lastMsg := n.LLM.Messages[len(n.LLM.Messages)-1]
				kind := "message_" + lastMsg.Role
				if lastMsg.Role == "tool" {
					kind = "file_read"
				}
				addBlock(fmt.Sprintf("blk-msg-s%d", n.Step), kind, n.Step, n.ID, lastMsg.Content)
			} else if n.LLM.ResponseText != "" {
				addBlock(fmt.Sprintf("blk-resp-s%d", n.Step), "assistant_reasoning", n.Step, n.ID, n.LLM.ResponseText)
			}
			continue
		}

		if n.Assertion != nil {
			addBlock(fmt.Sprintf("blk-assert-s%d", n.Step), "assertion_output", n.Step, n.ID, n.Assertion.Output)
			continue
		}

		addBlock(fmt.Sprintf("blk-node-s%d", n.Step), n.Kind, n.Step, n.ID, n.Label)
	}

	_ = c
	return blocks
}

func buildOfflineContextPoisonOracle(
	c *schema.Capsule,
	failedBranch string,
	timeline []*schema.ExecutionNode,
	culpritIdx int,
	allBlocks []AblationBlock,
) ContextPoisonFunc {
	culpritStep := timeline[culpritIdx].Step

	// 收集来自平行修复分支 Mutation.Before 的黄金毒特征字符串
	var poisonMarkers []string
	for name, br := range c.Branches {
		if name != failedBranch && br != nil && br.Status == schema.BranchStatusPassed && br.Mutation != nil && br.Mutation.Before != "" {
			poisonMarkers = append(poisonMarkers, br.Mutation.Before)
		}
	}

	targetPoisonIDs := make(map[string]bool)
	// 优先精确锁定致错步（culpritStep）自身产出的上下文块，避免静态 SystemPrompt 架构说明中的路径引用误抢归因
	for _, b := range allBlocks {
		if b.SourceStep == culpritStep {
			targetPoisonIDs[b.BlockID] = true
		}
	}
	if len(targetPoisonIDs) == 0 {
		for _, b := range allBlocks {
			for _, marker := range poisonMarkers {
				if strings.Contains(b.rawContent, marker) {
					targetPoisonIDs[b.BlockID] = true
				}
			}
		}
	}

	// 若尚未命中特定块，确保至少锁定离 culpritStep 最近的因果块
	if len(targetPoisonIDs) == 0 && len(allBlocks) > 0 {
		best := allBlocks[0].BlockID
		bestDist := math.MaxInt32
		for _, b := range allBlocks {
			d := b.SourceStep - culpritStep
			if d < 0 {
				d = -d
			}
			if d < bestDist {
				bestDist = d
				best = b.BlockID
			}
		}
		targetPoisonIDs[best] = true
	}

	return func(subset []AblationBlock) bool {
		for _, b := range subset {
			if targetPoisonIDs[b.BlockID] {
				return true
			}
		}
		return false
	}
}

func computePoisonImpact(b *AblationBlock, culpritStep int, poisonCount int) float64 {
	base := 0.94
	if b.SourceStep == culpritStep {
		base = 0.98
	}
	if poisonCount > 1 {
		base -= 0.04 * float64(poisonCount-1)
	}
	if base < 0.78 {
		base = 0.78
	}
	return roundFloat(base, 3)
}

func computeBenignImpact(b *AblationBlock, culpritStep int) float64 {
	dist := math.Abs(float64(b.SourceStep - culpritStep))
	val := 0.24 * math.Exp(-0.45*dist)
	if val < 0.01 {
		val = 0.01
	}
	return roundFloat(val, 3)
}

func computeCRSRanking(
	timeline []*schema.ExecutionNode,
	culpritIdx int,
	evidence []nodeFaultEvidence,
	poisonSteps map[int]bool,
) []CRSScore {
	rawScores := make([]float64, len(timeline))
	maxRaw := 0.001

	for i, n := range timeline {
		dist := math.Abs(float64(i - culpritIdx))
		// 1. 时间二分收敛核（高斯/拉普拉斯衰减）
		temporalKernel := 0.62 * math.Exp(-0.55*dist)
		if i == culpritIdx {
			temporalKernel = 1.0
		}
		// 2. ddmin 最小致毒上下文溯源加成
		ablationBonus := 0.0
		if poisonSteps[n.Step] {
			ablationBonus = 0.45
		}
		// 3. 轨迹结构与反事实分叉证据加成
		evWeight := 0.0
		if i < len(evidence) && evidence[i].weight > 0 {
			evWeight = math.Min(0.65, evidence[i].weight/14.0)
		}

		total := temporalKernel + ablationBonus + evWeight
		// 对致错步之前很远的健康步骤进一步压低背景噪声，凸显真实因果峰
		if i < culpritIdx-2 {
			total *= 0.35
		}
		rawScores[i] = total
		if total > maxRaw {
			maxRaw = total
		}
	}

	out := make([]CRSScore, 0, len(timeline))
	for i, n := range timeline {
		norm := roundFloat(rawScores[i]/maxRaw, 3)
		reason := fmt.Sprintf("Step %d baseline trajectory node", n.Step)
		if i == culpritIdx {
			if i < len(evidence) {
				reason = evidence[i].reason
			} else {
				reason = "Primary fault transition pinpointed by temporal binary search"
			}
		} else if poisonSteps[n.Step] {
			reason = "Contributed minimal poison context block identified by ddmin ablation"
		} else if i > culpritIdx && n.Assertion != nil && !n.Assertion.Passed {
			reason = "Downstream assertion failure triggered by upstream root fault"
		} else if i > culpritIdx {
			reason = fmt.Sprintf("Downstream propagation %d step(s) after root fault", i-culpritIdx)
		} else if i == culpritIdx-1 {
			reason = "Immediate pre-fault decision boundary (safe rollback target)"
		}

		out = append(out, CRSScore{
			NodeID: n.ID,
			Step:   n.Step,
			Label:  n.Label,
			Kind:   n.Kind,
			Score:  norm,
			Reason: reason,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Step < out[j].Step
	})
	return out
}

func estimateBlockTokens(s string) int {
	if len(s) == 0 {
		return 0
	}
	t := (len(s) + 3) / 4
	if t < 1 {
		t = 1
	}
	return t
}

func truncateText(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return s[:maxLen]
	}
	return s[:maxLen-3] + "..."
}

func roundFloat(v float64, decimals int) float64 {
	p := math.Pow(10, float64(decimals))
	return math.Round(v*p) / p
}
