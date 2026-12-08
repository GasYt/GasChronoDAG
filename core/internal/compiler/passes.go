package compiler

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/chronodag/chronodag/internal/kvcache"
	"github.com/chronodag/chronodag/pkg/schema"
)

// passArtifacts 记录单步 Snapshot 经过所选优化流水线编译后的变换明细、IR 状态更新及虚拟页表。
type passArtifacts struct {
	Snapshot      *schema.LLMSnapshot
	IRNodes       []IRNode
	IREdges       []IREdge
	Diffs         []CompilerDiff
	Pages         []VirtualPage
	PassesApplied []string
}

// compileSingleSnapshot 按优化等级（O0 / O1 / O2 / O3）在单步克隆快照上依次运行正交优化 Pass。
func compileSingleSnapshot(orig *schema.LLMSnapshot, stepNum int, optLevel string) *passArtifacts {
	snap := orig.Clone()
	if snap == nil {
		snap = &schema.LLMSnapshot{}
	}
	nodes, edges := LiftSnapshotToIR(snap, stepNum)

	res := &passArtifacts{
		Snapshot:      snap,
		IRNodes:       nodes,
		IREdges:       edges,
		Diffs:         make([]CompilerDiff, 0),
		Pages:         make([]VirtualPage, 0),
		PassesApplied: EnabledPasses(optLevel),
	}

	level := NormalizeOptLevel(optLevel)
	if level == OptLevelO0 {
		return res
	}

	// Pass 1 (O1+): CanonicalPrefixHoist —— 工具字典序规范化 + 动态时间戳/UUID 剥离下沉至尾部
	runCanonicalPrefixHoist(res, stepNum)
	if level == OptLevelO1 {
		return res
	}

	// Pass 2 (O2+): DeadReadElimination —— 反向活跃分析消除被覆写/重读的历史陈旧大文件块
	runDeadReadElimination(res, stepNum)

	// Pass 3 (O2+): FailedLoopFolding —— 折叠已跨越的连续报错-重试死循环子图
	runFailedLoopFolding(res, stepNum)
	if level == OptLevelO2 {
		return res
	}

	// Pass 4 (O3): VirtualPageSwap —— KV 友好的分代水位线（Epoch-Quantized）冷页换出与页目录生成
	runVirtualPageSwap(res, stepNum)
	return res
}

// NormalizeOptLevel 归一化用户输入优化级别字符串（支持 "O0"~"-O3"、"0"~"3" 等写法）。
func NormalizeOptLevel(opt string) string {
	cleaned := strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(opt), "-")))
	switch cleaned {
	case "O0", "0":
		return OptLevelO0
	case "O1", "1":
		return OptLevelO1
	case "O2", "2":
		return OptLevelO2
	case "O3", "3":
		return OptLevelO3
	default:
		return OptLevelO2
	}
}

// EnabledPasses 返回指定优化级别所启用的正交 Pass 列表。
func EnabledPasses(opt string) []string {
	switch NormalizeOptLevel(opt) {
	case OptLevelO0:
		return []string{}
	case OptLevelO1:
		return []string{PassCanonicalPrefixHoist}
	case OptLevelO2:
		return []string{
			PassCanonicalPrefixHoist,
			PassDeadReadElimination,
			PassFailedLoopFolding,
		}
	case OptLevelO3:
		return []string{
			PassCanonicalPrefixHoist,
			PassDeadReadElimination,
			PassFailedLoopFolding,
			PassVirtualPageSwap,
		}
	default:
		return []string{}
	}
}

// runCanonicalPrefixHoist 执行 O1 前缀提升：
// 1. 将 MCP / Function Tools 严格按 Name 字典序重排并递归规范化 Schema Map；
// 2. 扫描 SystemPrompt（以及前导 system 消息）中的动态时间戳、UUID、Nonce，替换为静态占位符，
//    并将提取出的运行时易变元信息仅下沉追加至当前步最后一条消息尾部，从而实现跨步前缀 100% 字节级冻结。
func runCanonicalPrefixHoist(art *passArtifacts, stepNum int) {
	snap := art.Snapshot

	// 1. 工具列表字典序重排
	if len(snap.Tools) > 1 {
		origOrder := make([]string, len(snap.Tools))
		alreadySorted := true
		for i, t := range snap.Tools {
			origOrder[i] = t.Name
			if i > 0 && snap.Tools[i-1].Name > t.Name {
				alreadySorted = false
			}
		}
		if !alreadySorted {
			beforeToks := countToolsTokens(snap.Tools)
			sort.SliceStable(snap.Tools, func(i, j int) bool {
				return snap.Tools[i].Name < snap.Tools[j].Name
			})
			newOrder := make([]string, len(snap.Tools))
			for i, t := range snap.Tools {
				newOrder[i] = t.Name
			}
			afterToks := countToolsTokens(snap.Tools)
			art.Diffs = append(art.Diffs, CompilerDiff{
				Pass:         PassCanonicalPrefixHoist,
				Step:         stepNum,
				Target:       "tools",
				Before:       "[" + strings.Join(origOrder, ", ") + "]",
				After:        "[" + strings.Join(newOrder, ", ") + "]",
				TokensBefore: beforeToks,
				TokensAfter:  afterToks,
				SavedTokens:  maxZero(beforeToks - afterToks),
				Reason:       "Canonicalized MCP/Tool schema order lexicographically to eliminate prefix cache thrashing",
			})
			for i := range art.IRNodes {
				if art.IRNodes[i].Kind == IRKindToolSchema {
					art.IRNodes[i].Status = IRStatusHoisted
					art.IRNodes[i].PassApplied = PassCanonicalPrefixHoist
				}
			}
		}
	}

	// 2. 剥离 SystemPrompt 中的动态熵并下沉至当前步末尾消息
	var extractedVolatile []string
	if snap.SystemPrompt != "" {
		beforeSys := snap.SystemPrompt
		cleanedSys, extracted := stripVolatileEntropy(beforeSys)
		if len(extracted) > 0 && cleanedSys != beforeSys {
			beforeToks := kvcache.CountTokens(beforeSys)
			afterToks := kvcache.CountTokens(cleanedSys)
			snap.SystemPrompt = cleanedSys
			extractedVolatile = append(extractedVolatile, extracted...)

			art.Diffs = append(art.Diffs, CompilerDiff{
				Pass:         PassCanonicalPrefixHoist,
				Step:         stepNum,
				Target:       "system",
				Before:       compactPreview(beforeSys, 120),
				After:        compactPreview(cleanedSys, 120),
				TokensBefore: beforeToks,
				TokensAfter:  afterToks,
				SavedTokens:  maxZero(beforeToks - afterToks),
				Reason:       fmt.Sprintf("Hoisted static system prefix and sank %d volatile timestamp/UUID item(s) to tail turn", len(extracted)),
			})
			for i := range art.IRNodes {
				if art.IRNodes[i].Kind == IRKindStaticSystem && art.IRNodes[i].MessageIndex == -1 {
					art.IRNodes[i].Status = IRStatusHoisted
					art.IRNodes[i].PassApplied = PassCanonicalPrefixHoist
					art.IRNodes[i].CompiledTokens = afterToks
					art.IRNodes[i].Preview = compactPreview(cleanedSys, 88)
				}
			}
		}
	}

	// 检查前导 system 角色消息中的动态熵
	for mIdx := 0; mIdx < len(snap.Messages); mIdx++ {
		if strings.ToLower(snap.Messages[mIdx].Role) != "system" {
			break
		}
		beforeMsg := snap.Messages[mIdx].Content
		cleanedMsg, extracted := stripVolatileEntropy(beforeMsg)
		if len(extracted) > 0 && cleanedMsg != beforeMsg {
			bTok := kvcache.CountTokens(beforeMsg)
			aTok := kvcache.CountTokens(cleanedMsg)
			snap.Messages[mIdx].Content = cleanedMsg
			extractedVolatile = append(extractedVolatile, extracted...)
			updateMessageIRNode(art.IRNodes, mIdx, IRStatusHoisted, PassCanonicalPrefixHoist, aTok, cleanedMsg)
			art.Diffs = append(art.Diffs, CompilerDiff{
				Pass:         PassCanonicalPrefixHoist,
				Step:         stepNum,
				Target:       fmt.Sprintf("messages[%d]", mIdx),
				Before:       compactPreview(beforeMsg, 110),
				After:        compactPreview(cleanedMsg, 110),
				TokensBefore: bTok,
				TokensAfter:  aTok,
				SavedTokens:  maxZero(bTok - aTok),
				Reason:       "Hoisted leading system message by stripping dynamic runtime entropy",
			})
		}
	}

	// 将剥离出的易变信息下沉至最后一条活跃消息末尾（绝不污染中间已提交历史消息）
	if len(extractedVolatile) > 0 && len(snap.Messages) > 0 {
		lastIdx := len(snap.Messages) - 1
		tailFooter := "\n[ContextCC::VolatileTail " + strings.Join(extractedVolatile, " | ") + "]"
		snap.Messages[lastIdx].Content += tailFooter
		newToks := kvcache.CountTokens(snap.Messages[lastIdx].Content)
		for i := range art.IRNodes {
			if art.IRNodes[i].MessageIndex == lastIdx {
				art.IRNodes[i].CompiledTokens = newToks
				break
			}
		}
	}
}

func stripVolatileEntropy(text string) (string, []string) {
	extracted := make([]string, 0, 4)
	out := text

	// 1. 提取 ISO-8601 时间戳
	isoMatches := reIRTimestamp.FindAllString(out, -1)
	if len(isoMatches) > 0 {
		for _, m := range isoMatches {
			extracted = append(extracted, "ts="+strings.TrimSpace(m))
		}
		out = reIRTimestamp.ReplaceAllString(out, "<STATIC_TIMESTAMP>")
	}

	// 2. 提取 UUIDv4
	uuidMatches := reIRUUID.FindAllString(out, -1)
	if len(uuidMatches) > 0 {
		for _, m := range uuidMatches {
			extracted = append(extracted, "uuid="+m)
		}
		out = reIRUUID.ReplaceAllString(out, "<STATIC_UUID>")
	}

	// 3. 提取带关键字的 Unix Epoch 时间戳行
	if reIREpochLine.MatchString(out) {
		subMatches := reIREpochLine.FindAllStringSubmatch(out, -1)
		for _, sm := range subMatches {
			if len(sm) >= 3 {
				extracted = append(extracted, "epoch="+sm[2])
			}
		}
		out = reIREpochLine.ReplaceAllString(out, "${1}<STATIC_EPOCH>${3}")
	}

	// 4. 提取带关键字的动态 Session / Request / Trace Nonce 行
	if reIRNonceLine.MatchString(out) {
		subMatches := reIRNonceLine.FindAllStringSubmatch(out, -1)
		for _, sm := range subMatches {
			if len(sm) >= 3 && !strings.Contains(sm[2], "STATIC_") {
				extracted = append(extracted, "nonce="+sm[2])
			}
		}
		out = reIRNonceLine.ReplaceAllString(out, "${1}<STATIC_NONCE>${3}")
	}

	return out, extracted
}

// runDeadReadElimination 执行 O2 反向活跃度分析（Backward Liveness Analysis）：
// 若某次历史 FileRead(path) 在后续消息中已被同一路径的 FileWrite(path) 覆写或被更新的 FileRead(path) 重读，
// 则将该陈旧大块读取原地折叠为确定性内容寻址墓碑指针，在大幅削减冗余 Token 的同时保持后续步前缀稳定。
func runDeadReadElimination(art *passArtifacts, stepNum int) {
	snap := art.Snapshot
	if len(snap.Messages) < 2 {
		return
	}

	// 建立 MessageIndex -> IRNode 索引
	irByMsg := make(map[int]*IRNode, len(snap.Messages))
	for i := range art.IRNodes {
		if art.IRNodes[i].MessageIndex >= 0 {
			irByMsg[art.IRNodes[i].MessageIndex] = &art.IRNodes[i]
		}
	}

	// 反向扫描活跃集：seenLatest[resourceKey] 记录杀死早期读取的最新消息下标
	seenLatest := make(map[string]int)

	for mIdx := len(snap.Messages) - 1; mIdx >= 0; mIdx-- {
		node, ok := irByMsg[mIdx]
		if !ok || node.ResourceKey == "" {
			continue
		}

		switch node.Kind {
		case IRKindFileWrite:
			if _, exists := seenLatest[node.ResourceKey]; !exists {
				seenLatest[node.ResourceKey] = mIdx
			}

		case IRKindFileRead:
			if killerIdx, killed := seenLatest[node.ResourceKey]; killed {
				origContent := snap.Messages[mIdx].Content
				origToks := kvcache.CountTokens(origContent)
				// 仅折叠有实际节省价值的陈旧读取块（> 24 tokens），避免把短墓碑膨胀
				if origToks > 24 && !strings.HasPrefix(origContent, "[ContextCC::") {
					tombstone := fmt.Sprintf(
						"[ContextCC::Tombstone pass=DeadReadElimination resource=%q sha256=%s orig_tokens=%d]",
						node.ResourceKey, shortHash(origContent), origToks,
					)
					afterToks := kvcache.CountTokens(tombstone)
					if afterToks < origToks {
						snap.Messages[mIdx].Content = tombstone
						node.Status = IRStatusEliminated
						node.PassApplied = PassDeadReadElimination
						node.CompiledTokens = afterToks
						node.Preview = tombstone

						art.Diffs = append(art.Diffs, CompilerDiff{
							Pass:         PassDeadReadElimination,
							Step:         stepNum,
							Target:       fmt.Sprintf("messages[%d] (%s)", mIdx, node.ResourceKey),
							Before:       compactPreview(origContent, 120),
							After:        tombstone,
							TokensBefore: origToks,
							TokensAfter:  afterToks,
							SavedTokens:  origToks - afterToks,
							Reason:       fmt.Sprintf("Killed stale FileRead of %q superseded at messages[%d]", node.ResourceKey, killerIdx),
						})
					}
				}
			} else {
				seenLatest[node.ResourceKey] = mIdx
			}
		}
	}
}

// runFailedLoopFolding 执行 O2 连续报错-重试子图折叠：
// 识别历史对话中（保留末尾最近 2 条活跃上下文不折叠，确保当前步即时诊断信息完整）
// 已被跨越的连续 [Reasoning/ToolCall <-> ErrorTrace] 死循环或已恢复的冗长报错堆栈，
// 在不破坏 user/assistant/tool 消息槽位对齐与 toolCallID 约束的前提下原地折叠为紧凑确定性摘要帧。
func runFailedLoopFolding(art *passArtifacts, stepNum int) {
	snap := art.Snapshot
	// 至少保留末尾 2 条活跃消息不参与历史折叠，保证模型对当前最新错误的即时可见性
	safeUpper := len(snap.Messages) - 2
	if safeUpper <= 0 {
		return
	}

	irByMsg := make(map[int]*IRNode, len(snap.Messages))
	for i := range art.IRNodes {
		if art.IRNodes[i].MessageIndex >= 0 {
			irByMsg[art.IRNodes[i].MessageIndex] = &art.IRNodes[i]
		}
	}

	i := 0
	for i < safeUpper {
		node := irByMsg[i]
		if node == nil || (node.Kind != IRKindErrorTrace && !isRetryReasoningAheadOfError(i, safeUpper, irByMsg)) {
			i++
			continue
		}

		// 向后贪心扩展连续的 [Reasoning <-> ErrorTrace] 报错重试区间
		spanStart := i
		spanEnd := i
		errorCount := 0
		var firstErrDigest string
		var primaryResource string

		for j := i; j < safeUpper; j++ {
			nj := irByMsg[j]
			if nj == nil {
				break
			}
			if nj.Kind == IRKindErrorTrace {
				errorCount++
				spanEnd = j
				if firstErrDigest == "" {
					firstErrDigest = extractFirstErrorLine(snap.Messages[j].Content)
				}
				if primaryResource == "" && nj.ResourceKey != "" {
					primaryResource = nj.ResourceKey
				}
				continue
			}
			if nj.Kind == IRKindReasoning && j+1 < safeUpper && irByMsg[j+1] != nil && irByMsg[j+1].Kind == IRKindErrorTrace {
				continue
			}
			break
		}

		// 触发条件：连续 >= 2 次报错重试循环，或单次已被跨越的超长历史报错栈（> 55 tokens）
		shouldFold := errorCount >= 2
		if !shouldFold && errorCount == 1 {
			for k := spanStart; k <= spanEnd; k++ {
				if irByMsg[k] != nil && irByMsg[k].Kind == IRKindErrorTrace && kvcache.CountTokens(snap.Messages[k].Content) > 55 {
					shouldFold = true
					break
				}
			}
		}

		if !shouldFold {
			i = spanEnd + 1
			continue
		}

		if primaryResource == "" {
			primaryResource = "test_runner"
		}

		var spanBeforeTokens, spanAfterTokens int
		var firstBeforePreview string

		for k := spanStart; k <= spanEnd; k++ {
			orig := snap.Messages[k].Content
			if strings.HasPrefix(orig, "[ContextCC::") {
				continue
			}
			origTok := kvcache.CountTokens(orig)
			var replacement string
			if k == spanStart {
				firstBeforePreview = compactPreview(orig, 120)
				replacement = fmt.Sprintf(
					"[ContextCC::FoldedFailedLoop attempts=%d target=%q digest=%q sha256=%s]",
					errorCount, primaryResource, firstErrDigest, shortHash(orig),
				)
			} else {
				replacement = fmt.Sprintf("[ContextCC::FoldedRetryFrame sha256=%s]", shortHash(orig))
			}

			newTok := kvcache.CountTokens(replacement)
			if newTok < origTok {
				snap.Messages[k].Content = replacement
				spanBeforeTokens += origTok
				spanAfterTokens += newTok
				if nk := irByMsg[k]; nk != nil {
					nk.Status = IRStatusFolded
					nk.PassApplied = PassFailedLoopFolding
					nk.CompiledTokens = newTok
					nk.Preview = replacement
				}
			} else {
				spanBeforeTokens += origTok
				spanAfterTokens += origTok
			}
		}

		if spanBeforeTokens > spanAfterTokens {
			summaryFrame := snap.Messages[spanStart].Content
			art.Diffs = append(art.Diffs, CompilerDiff{
				Pass:         PassFailedLoopFolding,
				Step:         stepNum,
				Target:       fmt.Sprintf("messages[%d..%d]", spanStart, spanEnd),
				Before:       firstBeforePreview,
				After:        summaryFrame,
				TokensBefore: spanBeforeTokens,
				TokensAfter:  spanAfterTokens,
				SavedTokens:  spanBeforeTokens - spanAfterTokens,
				Reason:       fmt.Sprintf("Folded %d-attempt failed error-retry loop on %q into deterministic summary frame", errorCount, primaryResource),
			})
		}

		i = spanEnd + 1
	}
}

func isRetryReasoningAheadOfError(idx, upper int, irByMsg map[int]*IRNode) bool {
	cur := irByMsg[idx]
	next := irByMsg[idx+1]
	if cur == nil || next == nil || idx+1 >= upper {
		return false
	}
	return cur.Kind == IRKindReasoning && next.Kind == IRKindErrorTrace
}

func extractFirstErrorLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if reErrorSignature.MatchString(trimmed) || strings.Contains(strings.ToLower(trimmed), "error") || strings.Contains(trimmed, "FAIL") {
			if len(trimmed) > 64 {
				return kvcache.ExtractUTF8Snippet(trimmed, 16, 60)
			}
			return trimmed
		}
	}
	return compactPreview(text, 56)
}

// runVirtualPageSwap 执行 O3 KV 感知的分代水位线（Epoch-Quantized）虚拟上下文换页：
// - 保留末尾 HotWindowMessages (4 条) 热窗口常驻活跃上下文；
// - 对早期冷区按 EpochQuantum (4 条) 分代对齐计算换出水位线（避免逐轮滑动破坏 KV-Cache 前缀连续性！）；
// - 将冷区大块消息（> 36 tokens）换出至内容寻址 VirtualPage 页表，原地保留紧凑确定性虚拟页句柄，
//   并在末尾维护紧凑 PageDirectory 索引以便模型按页号缺页中断（Page-Fault）调回。
func runVirtualPageSwap(art *passArtifacts, stepNum int) {
	const (
		hotWindowMessages = 4
		epochQuantum      = 4
		minPageTokens     = 36
	)

	snap := art.Snapshot
	totalMsgs := len(snap.Messages)
	if totalMsgs <= hotWindowMessages {
		return
	}

	rawCold := totalMsgs - hotWindowMessages
	coldCutoff := (rawCold / epochQuantum) * epochQuantum
	// 若总消息已超过热窗口但尚未凑满首个完整分代，且早期存在超大块（> 90 tokens），至少开放前 rawCold 条冷换页
	if coldCutoff == 0 && rawCold >= 2 {
		coldCutoff = 2
	}
	if coldCutoff > rawCold {
		coldCutoff = rawCold
	}

	irByMsg := make(map[int]*IRNode, totalMsgs)
	for i := range art.IRNodes {
		if art.IRNodes[i].MessageIndex >= 0 {
			irByMsg[art.IRNodes[i].MessageIndex] = &art.IRNodes[i]
		}
	}

	pageIDs := make([]string, 0, coldCutoff)

	for mIdx := 0; mIdx < coldCutoff; mIdx++ {
		orig := snap.Messages[mIdx].Content
		if strings.HasPrefix(orig, "[ContextCC::") {
			continue
		}
		// 保留首条简短用户根目标指令常驻，防止丢失顶层任务意图（除非首条本身携带超大附件 > 140 tokens）
		origTok := kvcache.CountTokens(orig)
		if mIdx == 0 && strings.ToLower(snap.Messages[mIdx].Role) == "user" && origTok <= 140 {
			continue
		}
		if origTok <= minPageTokens {
			continue
		}

		cHash := shortHash(orig)
		pageID := "pg_" + cHash
		kind := IRKindReasoning
		resKey := ""
		if node := irByMsg[mIdx]; node != nil {
			kind = node.Kind
			resKey = node.ResourceKey
		}
		summary := compactPreview(orig, 52)

		ptrText := fmt.Sprintf(
			"[ContextCC::VPagePtr page=%q kind=%s key=%q summary=%q orig_tokens=%d]",
			pageID, kind, resKey, summary, origTok,
		)
		afterTok := kvcache.CountTokens(ptrText)
		if afterTok >= origTok {
			continue
		}

		snap.Messages[mIdx].Content = ptrText
		pageIDs = append(pageIDs, pageID)
		art.Pages = append(art.Pages, VirtualPage{
			PageID:         pageID,
			Kind:           kind,
			ResourceKey:    resKey,
			ContentHash:    cHash,
			OriginalTokens: origTok,
			Summary:        summary,
		})

		if node := irByMsg[mIdx]; node != nil {
			node.Status = IRStatusPagedOut
			node.PassApplied = PassVirtualPageSwap
			node.CompiledTokens = afterTok
			node.Preview = ptrText
		}

		art.Diffs = append(art.Diffs, CompilerDiff{
			Pass:         PassVirtualPageSwap,
			Step:         stepNum,
			Target:       fmt.Sprintf("messages[%d] -> %s", mIdx, pageID),
			Before:       compactPreview(orig, 110),
			After:        ptrText,
			TokensBefore: origTok,
			TokensAfter:  afterTok,
			SavedTokens:  origTok - afterTok,
			Reason:       fmt.Sprintf("Swapped cold %s block (epoch cutoff=%d) to content-addressed virtual page %s", kind, coldCutoff, pageID),
		})
	}

	// 将紧凑虚拟页目录挂载在最后一条活跃消息尾部（零前缀侵入）
	if len(pageIDs) > 0 && len(snap.Messages) > 0 {
		lastIdx := len(snap.Messages) - 1
		dirLine := fmt.Sprintf("\n[ContextCC::PageDirectory resident_pages=%d ids=%s]", len(pageIDs), strings.Join(pageIDs, ","))
		snap.Messages[lastIdx].Content += dirLine
		if node := irByMsg[lastIdx]; node != nil {
			node.CompiledTokens = kvcache.CountTokens(snap.Messages[lastIdx].Content)
		}
	}
}

func updateMessageIRNode(nodes []IRNode, msgIdx int, status, pass string, newTokens int, preview string) {
	for i := range nodes {
		if nodes[i].MessageIndex == msgIdx {
			nodes[i].Status = status
			nodes[i].PassApplied = pass
			nodes[i].CompiledTokens = newTokens
			nodes[i].Preview = compactPreview(preview, 88)
			return
		}
	}
}

func countToolsTokens(tools []schema.ToolDef) int {
	raw, _ := json.Marshal(tools)
	return kvcache.CountTokens(string(raw))
}

func maxZero(v int) int {
	if v < 0 {
		return 0
	}
	return v
}
