package kvcache

import (
	"fmt"
	"regexp"
	"sort"

	"github.com/chronodag/chronodag/pkg/schema"
)

// BustRootCause 枚举五类核心 KV-Cache 前缀击穿物理根因。
type BustRootCause string

const (
	RootCauseDynamicTimestamp  BustRootCause = "DYNAMIC_TIMESTAMP"
	RootCauseToolSchemaReorder BustRootCause = "TOOL_SCHEMA_REORDER"
	RootCauseMidHistoryEdit    BustRootCause = "MID_HISTORY_EDIT"
	RootCauseCacheEviction     BustRootCause = "CACHE_EVICTION"
	RootCauseBelowMinThreshold BustRootCause = "BELOW_MIN_THRESHOLD"
)

// BustEvent 记录单次 KV-Cache 前缀击穿的字节级显微镜取证事件。
type BustEvent struct {
	Step               int           `json:"step"`
	NodeID             string        `json:"nodeID"`
	DivergedByteOffset int           `json:"divergedByteOffset"`
	DivergedTokenIndex int           `json:"divergedTokenIndex"`
	CulpritSection     string        `json:"culpritSection"`
	RootCause          BustRootCause `json:"rootCause"`
	BeforeSnippet      string        `json:"beforeSnippet"`
	AfterSnippet       string        `json:"afterSnippet"`
	LostTokens         int           `json:"lostTokens"`
	WastedUSD          float64       `json:"wastedUSD"`
	ExtraTTFTMs        float64       `json:"extraTTFTMs"`
	Explanation        string        `json:"explanation"`
}

// StepCacheMetrics 记录分支轨迹中单个 LLM 推理步的 KV-Cache 命中/未命中、费用浪费与延迟增量指标。
type StepCacheMetrics struct {
	NodeID              string        `json:"nodeID"`
	Step                int           `json:"step"`
	Label               string        `json:"label"`
	TotalTokens         int           `json:"totalTokens"`
	HitTokens           int           `json:"hitTokens"`
	MissTokens          int           `json:"missTokens"`
	AlignedHitBlocks    int           `json:"alignedHitBlocks"`
	UnalignedTailTokens int           `json:"unalignedTailTokens"`
	HitRate             float64       `json:"hitRate"`
	ActualCostUSD       float64       `json:"actualCostUSD"`
	IdealCostUSD        float64       `json:"idealCostUSD"`
	WastedUSD           float64       `json:"wastedUSD"`
	EstimatedTTFTMs     float64       `json:"estimatedTTFTMs"`
	ExtraTTFTMs         float64       `json:"extraTTFTMs"`
	SectionBreakdown    SectionTokens `json:"sectionBreakdown"`
	BustEvents          []BustEvent   `json:"bustEvents"`
}

// AnalysisReport 汇总整条执行分支在特定后端策略下的全链路 KV-Cache 剖析报告。
type AnalysisReport struct {
	CapsuleID        string             `json:"capsuleID"`
	Branch           string             `json:"branch"`
	Backend          string             `json:"backend"`
	Policy           BackendPolicy      `json:"policy"`
	TotalSteps       int                `json:"totalSteps"`
	TotalInputTokens int                `json:"totalInputTokens"`
	TotalHitTokens   int                `json:"totalHitTokens"`
	TotalMissTokens  int                `json:"totalMissTokens"`
	HitRate          float64            `json:"hitRate"`
	TotalCostUSD     float64            `json:"totalCostUSD"`
	WastedUSD        float64            `json:"wastedUSD"`
	ExtraTTFTMs      float64            `json:"extraTTFTMs"`
	TotalTTFTMs      float64            `json:"totalTTFTMs"`
	EvictionCount    int                `json:"evictionCount"`
	BustCountByCause map[string]int     `json:"bustCountByCause"`
	Steps            []StepCacheMetrics `json:"steps"`
	BustEvents       []BustEvent        `json:"bustEvents"`
}

// SnapshotStep 封装供剖析器与上下文编译器共享的有序单步输入。
type SnapshotStep struct {
	NodeID   string
	Step     int
	Label    string
	Snapshot *schema.LLMSnapshot
}

// 动态熵（时间戳、UUID、请求随机数）正则匹配器，用于显微镜级 DYNAMIC_TIMESTAMP 归因。
var (
	reDynamicISO      = regexp.MustCompile(`20\d{2}[-/]\d{2}[-/]\d{2}[T\s]\d{2}:\d{2}(:\d{2}(\.\d+)?(Z|[+-]\d{2}:?\d{2})?)?`)
	reDynamicClock    = regexp.MustCompile(`\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:?\d{2})?`)
	reDynamicUUID     = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	reDynamicEpoch    = regexp.MustCompile(`\b1[6-9]\d{8}(\d{3})?\b`)
	reVolatileKeyword = regexp.MustCompile(`(?i)(timestamp|current[_-]?time|now|utc|session[_-]?id|request[_-]?id|nonce|trace[_-]?id)`)
)

// ExtractBranchSteps 从 Capsule 的指定分支回溯父指针链，提取按时间正序排列的去重 LLM 推理步列表。
func ExtractBranchSteps(capsule *schema.Capsule, branchName string) ([]SnapshotStep, string, error) {
	if capsule == nil {
		return nil, "", fmt.Errorf("kvcache: capsule is nil")
	}
	if branchName == "" {
		branchName = capsule.DefaultBranch
	}
	branch, ok := capsule.Branches[branchName]
	if !ok || branch == nil {
		// 若未找到指定分支名且存在唯一或默认分支，尝试回退
		if def, okDef := capsule.Branches[capsule.DefaultBranch]; okDef && def != nil && branchName == "" {
			branch = def
			branchName = capsule.DefaultBranch
		} else {
			return nil, branchName, fmt.Errorf("kvcache: branch %q not found in capsule %q", branchName, capsule.ID)
		}
	}

	// 沿 ParentID 回溯至根节点（带环检测保护）
	chain := make([]*schema.ExecutionNode, 0, len(capsule.Nodes))
	visited := make(map[string]struct{}, len(capsule.Nodes))
	curID := branch.HeadNodeID
	for curID != "" {
		if _, seen := visited[curID]; seen {
			break
		}
		visited[curID] = struct{}{}
		node, exists := capsule.Nodes[curID]
		if !exists || node == nil {
			break
		}
		chain = append(chain, node)
		curID = node.ParentID
	}

	// 反转为从根到头的严格时序
	for l, r := 0, len(chain)-1; l < r; l, r = l+1, r-1 {
		chain[l], chain[r] = chain[r], chain[l]
	}

	// 若回溯链为空（如仅按 Branch 字段标记但未串起 HeadNodeID），按 Step 升序兜底扫描
	if len(chain) == 0 {
		for _, n := range capsule.Nodes {
			if n != nil && (n.Branch == branchName || branchName == "") {
				chain = append(chain, n)
			}
		}
		sort.Slice(chain, func(i, j int) bool {
			if chain[i].Step != chain[j].Step {
				return chain[i].Step < chain[j].Step
			}
			return chain[i].ID < chain[j].ID
		})
	}

	steps := make([]SnapshotStep, 0, len(chain))
	var lastReqNode *schema.ExecutionNode

	for _, node := range chain {
		if node.LLM == nil {
			continue
		}
		// 若同一轮推理拆分为相邻的 llm_request 与 llm_response 两个节点且输入上下文完全一致，合并去重以免重复计费
		if node.Kind == schema.NodeKindLLMResponse && lastReqNode != nil && lastReqNode.ID == node.ParentID {
			if samePromptInput(lastReqNode.LLM, node.LLM) {
				steps[len(steps)-1] = SnapshotStep{
					NodeID:   node.ID,
					Step:     node.Step,
					Label:    node.Label,
					Snapshot: node.LLM,
				}
				lastReqNode = nil
				continue
			}
		}
		if node.Kind == schema.NodeKindLLMRequest {
			lastReqNode = node
		} else {
			lastReqNode = nil
		}

		steps = append(steps, SnapshotStep{
			NodeID:   node.ID,
			Step:     node.Step,
			Label:    node.Label,
			Snapshot: node.LLM,
		})
	}

	return steps, branchName, nil
}

func samePromptInput(a, b *schema.LLMSnapshot) bool {
	if a == nil || b == nil {
		return false
	}
	if a.SystemPrompt != b.SystemPrompt || len(a.Tools) != len(b.Tools) || len(a.Messages) != len(b.Messages) {
		return false
	}
	for i := range a.Messages {
		if a.Messages[i].Role != b.Messages[i].Role || a.Messages[i].Content != b.Messages[i].Content {
			return false
		}
	}
	return true
}

// AnalyzeBranch 对胶囊中指定分支执行完整的 KV-Cache 前缀树仿真与击穿归因剖析。
func AnalyzeBranch(capsule *schema.Capsule, branchName string, backend string) (*AnalysisReport, error) {
	steps, resolvedBranch, err := ExtractBranchSteps(capsule, branchName)
	if err != nil {
		return nil, err
	}
	report := AnalyzeSteps(capsule.ID, resolvedBranch, steps, backend)
	return report, nil
}

// AnalyzeSteps 对一组按时间排序的 SnapshotStep 执行与后端策略绑定的 RadixTree KV-Cache 剖析。
func AnalyzeSteps(capsuleID, branchName string, steps []SnapshotStep, backend string) *AnalysisReport {
	policy := GetPolicy(backend)
	tree := NewRadixTree(policy)

	report := &AnalysisReport{
		CapsuleID:        capsuleID,
		Branch:           branchName,
		Backend:          policy.Name,
		Policy:           policy,
		TotalSteps:       len(steps),
		BustCountByCause: make(map[string]int),
		Steps:            make([]StepCacheMetrics, 0, len(steps)),
		BustEvents:       make([]BustEvent, 0),
	}

	var prevPrompt *SerializedPrompt
	var prevSnap *schema.LLMSnapshot

	for idx, st := range steps {
		prompt := SerializeSnapshot(st.Snapshot)
		totalTokens := len(prompt.Tokens)

		match := tree.MatchPrefix(prompt.Tokens)
		hitTokens := match.ActiveTokens
		if hitTokens > totalTokens {
			hitTokens = totalTokens
		}
		missTokens := totalTokens - hitTokens

		hitRate := 0.0
		if totalTokens > 0 {
			hitRate = roundFloat(float64(hitTokens)/float64(totalTokens), 6)
		}

		unalignedTail := 0
		if policy.BlockSizeTokens > 0 {
			unalignedTail = totalTokens % policy.BlockSizeTokens
		}

		actualCost := policy.ComputeStepCost(totalTokens, hitTokens)
		estTTFT := policy.EstimateTTFTMs(hitTokens, missTokens)

		stepBusts := make([]BustEvent, 0, 1)
		idealHitTokens := hitTokens

		// 第 0 步为冷启动建库，不视为缓存击穿；从第 1 步起进行显微镜级击穿检测
		if idx > 0 && prevPrompt != nil {
			bust, idealHit := diagnoseStepBust(st, prevSnap, prevPrompt, prompt, match, policy)
			if idealHit > idealHitTokens {
				idealHitTokens = idealHit
			}
			if bust != nil {
				stepBusts = append(stepBusts, *bust)
				report.BustEvents = append(report.BustEvents, *bust)
				report.BustCountByCause[string(bust.RootCause)]++
			}
		}

		idealCost := policy.ComputeStepCost(totalTokens, idealHitTokens)
		wastedUSD := roundFloat(maxFloat(0, actualCost-idealCost), 8)
		extraTTFT := policy.ExtraTTFTFromLostTokens(maxInt(0, idealHitTokens-hitTokens))

		// 确保单步指标与 BustEvent 的浪费指标一致
		if len(stepBusts) > 0 {
			stepBusts[0].WastedUSD = wastedUSD
			stepBusts[0].ExtraTTFTMs = extraTTFT
			report.BustEvents[len(report.BustEvents)-1].WastedUSD = wastedUSD
			report.BustEvents[len(report.BustEvents)-1].ExtraTTFTMs = extraTTFT
		}

		stepMetric := StepCacheMetrics{
			NodeID:              st.NodeID,
			Step:                st.Step,
			Label:               st.Label,
			TotalTokens:         totalTokens,
			HitTokens:           hitTokens,
			MissTokens:          missTokens,
			AlignedHitBlocks:    match.ActiveBlocks,
			UnalignedTailTokens: unalignedTail,
			HitRate:             hitRate,
			ActualCostUSD:       actualCost,
			IdealCostUSD:        idealCost,
			WastedUSD:           wastedUSD,
			EstimatedTTFTMs:     estTTFT,
			ExtraTTFTMs:         extraTTFT,
			SectionBreakdown:    prompt.Breakdown,
			BustEvents:          stepBusts,
		}
		report.Steps = append(report.Steps, stepMetric)

		report.TotalInputTokens += totalTokens
		report.TotalHitTokens += hitTokens
		report.TotalMissTokens += missTokens
		report.TotalCostUSD = roundFloat(report.TotalCostUSD+actualCost, 8)
		report.WastedUSD = roundFloat(report.WastedUSD+wastedUSD, 8)
		report.ExtraTTFTMs = roundFloat(report.ExtraTTFTMs+extraTTFT, 3)
		report.TotalTTFTMs = roundFloat(report.TotalTTFTMs+estTTFT, 3)

		// 将当前步词元前缀写入 RadixTree（可能触发 LRU 驱逐供后续步骤检测）
		tree.InsertPrefix(prompt.Tokens, st.Step)
		prevPrompt = prompt
		prevSnap = st.Snapshot
	}

	if report.TotalInputTokens > 0 {
		report.HitRate = roundFloat(float64(report.TotalHitTokens)/float64(report.TotalInputTokens), 6)
	}
	report.EvictionCount = tree.TotalEvictions()
	return report
}

// diagnoseStepBust 对比上一步与当前步的词元流及 RadixTree 匹配状态，定位精确击穿字节偏移与五大根因。
func diagnoseStepBust(
	st SnapshotStep,
	prevSnap *schema.LLMSnapshot,
	prevPrompt *SerializedPrompt,
	currPrompt *SerializedPrompt,
	match PrefixMatchResult,
	policy BackendPolicy,
) (*BustEvent, int) {
	prevLen := len(prevPrompt.Tokens)
	currLen := len(currPrompt.Tokens)
	potentialPrefix := minInt(prevLen, currLen)
	if potentialPrefix == 0 {
		return nil, match.ActiveTokens
	}

	// 计算理想零抖动情况下本步本可复用的最大块对齐 Token 数
	idealHitTokens := 0
	if potentialPrefix >= policy.MinPrefixTokens && policy.BlockSizeTokens > 0 {
		idealHitTokens = (potentialPrefix / policy.BlockSizeTokens) * policy.BlockSizeTokens
	}

	// 1. 寻找与上一步完整词元序列的最长公共前缀 (LCP)
	lcpTokens := longestCommonTokenPrefix(prevPrompt.Tokens, currPrompt.Tokens)

	// 计算上一步稳定前缀上界（即上一步完整上下文末尾；正常追加式对话中 currPrompt 应完整包含 prevPrompt）
	expectedAppendLCP := prevLen
	if currLen < expectedAppendLCP {
		expectedAppendLCP = currLen
	}

	// 优先检测物理显存池 LRU 驱逐（CACHE_EVICTION）：当前缀在 RadixTree 中命中曾驻留但已被驱逐的幽灵块，
	// 且历史匹配深度不亚于与紧邻上一步的公共前缀时，确认为容量驱逐导致的重算。
	if match.EvictedBlocks > 0 && (match.ActiveTokens+match.EvictedTokens) >= policy.MinPrefixTokens &&
		(match.ActiveTokens+match.EvictedTokens) >= (lcpTokens/policy.BlockSizeTokens)*policy.BlockSizeTokens {
		evictTokIdx := match.ActiveTokens
		divByte := byteOffsetAtToken(currPrompt, evictTokIdx)
		section := currPrompt.SectionAtToken(evictTokIdx)
		snip := ExtractUTF8Snippet(currPrompt.RawText, divByte, 84)
		reclaimedIdeal := match.ActiveTokens + match.EvictedTokens
		lost := maxInt(0, reclaimedIdeal-match.ActiveTokens)
		return &BustEvent{
			Step:               st.Step,
			NodeID:             st.NodeID,
			DivergedByteOffset: divByte,
			DivergedTokenIndex: evictTokIdx,
			CulpritSection:     section,
			RootCause:          RootCauseCacheEviction,
			BeforeSnippet:      snip,
			AfterSnippet:       snip,
			LostTokens:         lost,
			Explanation: fmt.Sprintf(
				"Prefix matched %d evicted KV blocks (%d tokens) previously evicted from %s block pool (capacity=%d blocks) at step %d",
				match.EvictedBlocks, match.EvictedTokens, policy.Name, policy.MaxCachedBlocks, match.EvictedAtStep,
			),
		}, maxInt(idealHitTokens, reclaimedIdeal)
	}

	// 情况 A：在已提交的历史前缀内部发生提前分叉（System / Tools / 历史 Messages 被篡改或重排）
	if lcpTokens < expectedAppendLCP {
		divByteCurr := byteOffsetAtToken(currPrompt, lcpTokens)
		divBytePrev := byteOffsetAtToken(prevPrompt, lcpTokens)
		section := currPrompt.SectionAtToken(lcpTokens)
		beforeSnip := ExtractUTF8Snippet(prevPrompt.RawText, divBytePrev, 84)
		afterSnip := ExtractUTF8Snippet(currPrompt.RawText, divByteCurr, 84)

		cause, explanation := classifyDivergenceCause(section, prevSnap, st.Snapshot, beforeSnip, afterSnip, divByteCurr, lcpTokens)

		// 若理想对齐命中原本高于实际命中，记录损失词元；即使总长暂低于 1024，前缀污染也损失了潜在连续性
		lostTokens := maxInt(0, idealHitTokens-match.ActiveTokens)
		if lostTokens == 0 && expectedAppendLCP > lcpTokens {
			lostTokens = expectedAppendLCP - lcpTokens
		}

		return &BustEvent{
			Step:               st.Step,
			NodeID:             st.NodeID,
			DivergedByteOffset: divByteCurr,
			DivergedTokenIndex: lcpTokens,
			CulpritSection:     section,
			RootCause:          cause,
			BeforeSnippet:      beforeSnip,
			AfterSnippet:       afterSnip,
			LostTokens:         lostTokens,
			Explanation:        explanation,
		}, maxInt(idealHitTokens, match.ActiveTokens)
	}

	// 情况 B：前缀完全健康匹配，但长度未达到后端最小缓存启用阈值（BELOW_MIN_THRESHOLD）
	if lcpTokens > 0 && lcpTokens < policy.MinPrefixTokens && match.ActiveTokens == 0 {
		divByte := byteOffsetAtToken(currPrompt, lcpTokens)
		section := currPrompt.SectionAtToken(maxInt(0, lcpTokens-1))
		beforeSnip := ExtractUTF8Snippet(prevPrompt.RawText, maxInt(0, len(prevPrompt.RawText)-72), 72)
		afterSnip := ExtractUTF8Snippet(currPrompt.RawText, divByte, 72)
		return &BustEvent{
			Step:               st.Step,
			NodeID:             st.NodeID,
			DivergedByteOffset: divByte,
			DivergedTokenIndex: lcpTokens,
			CulpritSection:     section,
			RootCause:          RootCauseBelowMinThreshold,
			BeforeSnippet:      beforeSnip,
			AfterSnippet:       afterSnip,
			LostTokens:         lcpTokens,
			Explanation: fmt.Sprintf(
				"Matched clean prefix of %d tokens, below %s minimum cacheable threshold (%d tokens)",
				lcpTokens, policy.Name, policy.MinPrefixTokens,
			),
		}, 0
	}

	return nil, idealHitTokens
}

func classifyDivergenceCause(
	section string,
	prevSnap *schema.LLMSnapshot,
	currSnap *schema.LLMSnapshot,
	beforeSnip string,
	afterSnip string,
	byteOffset int,
	tokenIdx int,
) (BustRootCause, string) {
	// 1. 工具定义分区发生乱序或 Schema 字段抖动
	if section == "tools" {
		if prevSnap != nil && currSnap != nil && hasSameToolNamesReordered(prevSnap.Tools, currSnap.Tools) {
			return RootCauseToolSchemaReorder, fmt.Sprintf(
				"MCP/Tool schema registration order mutated at byte %d (token #%d), invalidating all downstream conversation KV blocks",
				byteOffset, tokenIdx,
			)
		}
		return RootCauseToolSchemaReorder, fmt.Sprintf(
			"Tool schema serialization diverged in section 'tools' at byte %d (token #%d)",
			byteOffset, tokenIdx,
		)
	}

	// 2. 检测动态时间戳、UUID 或会话 Nonce 注入（常见于 System Prompt 或首条元信息）
	combined := beforeSnip + " || " + afterSnip
	if isDynamicEntropyDiff(beforeSnip, afterSnip, combined) {
		return RootCauseDynamicTimestamp, fmt.Sprintf(
			"Volatile timestamp/UUID entropy mutated in '%s' at byte %d (token #%d), busting entire downstream prefix",
			section, byteOffset, tokenIdx,
		)
	}

	// 3. 历史消息或静态前缀中间发生非追加式篡改/裁剪
	return RootCauseMidHistoryEdit, fmt.Sprintf(
		"In-place mutation detected in committed prefix section '%s' at byte %d (token #%d)",
		section, byteOffset, tokenIdx,
	)
}

func isDynamicEntropyDiff(beforeSnip, afterSnip, combined string) bool {
	if (reDynamicISO.MatchString(beforeSnip) && reDynamicISO.MatchString(afterSnip)) ||
		(reDynamicUUID.MatchString(beforeSnip) && reDynamicUUID.MatchString(afterSnip)) ||
		(reDynamicClock.MatchString(beforeSnip) && reDynamicClock.MatchString(afterSnip)) ||
		(reDynamicEpoch.MatchString(beforeSnip) && reDynamicEpoch.MatchString(afterSnip)) {
		return true
	}
	if reVolatileKeyword.MatchString(combined) &&
		(reDynamicISO.MatchString(combined) || reDynamicClock.MatchString(combined) ||
			reDynamicUUID.MatchString(combined) || reDynamicEpoch.MatchString(combined)) {
		return true
	}
	return false
}

func hasSameToolNamesReordered(a, b []schema.ToolDef) bool {
	if len(a) < 2 || len(a) != len(b) {
		return false
	}
	identicalOrder := true
	namesA := make([]string, len(a))
	namesB := make([]string, len(b))
	for i := range a {
		namesA[i] = a[i].Name
		namesB[i] = b[i].Name
		if a[i].Name != b[i].Name {
			identicalOrder = false
		}
	}
	if identicalOrder {
		return false
	}
	sort.Strings(namesA)
	sort.Strings(namesB)
	for i := range namesA {
		if namesA[i] != namesB[i] {
			return false
		}
	}
	return true
}

func longestCommonTokenPrefix(a, b []Token) int {
	limit := minInt(len(a), len(b))
	for i := 0; i < limit; i++ {
		if a[i].ID != b[i].ID || a[i].Text != b[i].Text {
			return i
		}
	}
	return limit
}

func byteOffsetAtToken(p *SerializedPrompt, tokenIdx int) int {
	if p == nil || len(p.Tokens) == 0 {
		return 0
	}
	if tokenIdx <= 0 {
		return p.Tokens[0].ByteStart
	}
	if tokenIdx >= len(p.Tokens) {
		return len(p.RawText)
	}
	return p.Tokens[tokenIdx].ByteStart
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
