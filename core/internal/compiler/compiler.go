package compiler

import (
	"math"

	"github.com/chronodag/chronodag/internal/kvcache"
	"github.com/chronodag/chronodag/pkg/schema"
)

// CompileResult 汇总指定分支在特定优化级别（O0~O3）与后端策略下的完整编译对比报告、IR 图及产物上下文。
type CompileResult struct {
	CapsuleID            string             `json:"capsuleID"`
	Branch               string             `json:"branch"`
	OptLevel             string             `json:"optLevel"`
	Backend              string             `json:"backend"`
	BeforeTokens         int                `json:"beforeTokens"`
	AfterTokens          int                `json:"afterTokens"`
	SavedTokens          int                `json:"savedTokens"`
	ReductionPct         float64            `json:"reductionPct"`
	HeadBeforeTokens     int                `json:"headBeforeTokens"`
	HeadAfterTokens      int                `json:"headAfterTokens"`
	BeforeCacheHitRate   float64            `json:"beforeCacheHitRate"`
	AfterCacheHitRate    float64            `json:"afterCacheHitRate"`
	BeforeCostUSD        float64            `json:"beforeCostUSD"`
	AfterCostUSD         float64            `json:"afterCostUSD"`
	SavingsPct           float64            `json:"savingsPct"`
	BeforeTTFTMs         float64            `json:"beforeTTFTMs"`
	AfterTTFTMs          float64            `json:"afterTTFTMs"`
	TTFTSpeedup          float64            `json:"ttftSpeedup"`
	PassesApplied        []string           `json:"passesApplied"`
	Diffs                []CompilerDiff     `json:"diffs"`
	OriginalSystemPrompt string             `json:"originalSystemPrompt"`
	CompiledSystemPrompt string             `json:"compiledSystemPrompt"`
	OriginalTools        []schema.ToolDef   `json:"originalTools"`
	CompiledTools        []schema.ToolDef   `json:"compiledTools"`
	OriginalMessages     []schema.Message   `json:"originalMessages"`
	CompiledMessages     []schema.Message   `json:"compiledMessages"`
	IRNodes              []IRNode           `json:"irNodes"`
	IREdges              []IREdge           `json:"irEdges"`
	PageDirectory        []VirtualPage      `json:"pageDirectory"`
}

// CompileBranch 对胶囊中的指定分支执行全轨迹 O0/O1/O2/O3 编译，并联动 kvcache 引擎计算精确缓存与费用收益。
func CompileBranch(capsule *schema.Capsule, branchName string, optLevel string, backend string) (*CompileResult, error) {
	steps, resolvedBranch, err := kvcache.ExtractBranchSteps(capsule, branchName)
	if err != nil {
		return nil, err
	}
	return CompileSteps(capsule.ID, resolvedBranch, steps, optLevel, backend), nil
}

// CompileSnapshot 对单步 LLMSnapshot 独立运行指定优化等级编译（供代理 FORK / 单步编译模式直接调用）。
func CompileSnapshot(snap *schema.LLMSnapshot, stepNum int, optLevel string) (*schema.LLMSnapshot, []IRNode, []IREdge, []CompilerDiff) {
	art := compileSingleSnapshot(snap, stepNum, optLevel)
	return art.Snapshot, art.IRNodes, art.IREdges, art.Diffs
}

// CompileSteps 对有序多步推理轨迹同步执行编译，对比编译前（O0 原生轨迹）与编译后轨迹的 KV-Cache 物理收益。
func CompileSteps(
	capsuleID string,
	branchName string,
	steps []kvcache.SnapshotStep,
	optLevel string,
	backend string,
) *CompileResult {
	normOpt := NormalizeOptLevel(optLevel)
	policy := kvcache.GetPolicy(backend)

	beforeKV := kvcache.AnalyzeSteps(capsuleID, branchName, steps, policy.Name)

	compiledSteps := make([]kvcache.SnapshotStep, len(steps))
	allDiffs := make([]CompilerDiff, 0)
	seenDiffKey := make(map[string]struct{})
	pageMap := make(map[string]VirtualPage)
	orderedPages := make([]VirtualPage, 0)

	var headArtifact *passArtifacts
	var headOrigSnap *schema.LLMSnapshot

	for idx, st := range steps {
		art := compileSingleSnapshot(st.Snapshot, st.Step, normOpt)
		compiledSteps[idx] = kvcache.SnapshotStep{
			NodeID:   st.NodeID,
			Step:     st.Step,
			Label:    st.Label,
			Snapshot: art.Snapshot,
		}

		// 去重聚合跨步触发的编译 Diff（避免同一条历史墓碑在后续每一步重复刷屏，同时保留首次触发步号）
		for _, d := range art.Diffs {
			dedupKey := d.Pass + "|" + d.Target + "|" + d.After
			if _, exists := seenDiffKey[dedupKey]; !exists {
				seenDiffKey[dedupKey] = struct{}{}
				allDiffs = append(allDiffs, d)
			}
		}

		for _, pg := range art.Pages {
			if _, exists := pageMap[pg.PageID]; !exists {
				pageMap[pg.PageID] = pg
				orderedPages = append(orderedPages, pg)
			}
		}

		headArtifact = art
		headOrigSnap = st.Snapshot
	}

	afterKV := kvcache.AnalyzeSteps(capsuleID, branchName, compiledSteps, policy.Name)

	beforeTokens := beforeKV.TotalInputTokens
	afterTokens := afterKV.TotalInputTokens
	savedTokens := beforeTokens - afterTokens
	if savedTokens < 0 {
		savedTokens = 0
	}

	reductionPct := 0.0
	if beforeTokens > 0 && beforeTokens > afterTokens {
		reductionPct = roundPct(float64(beforeTokens-afterTokens) * 100.0 / float64(beforeTokens))
	}

	savingsPct := 0.0
	if beforeKV.TotalCostUSD > 0 && beforeKV.TotalCostUSD > afterKV.TotalCostUSD {
		savingsPct = roundPct((beforeKV.TotalCostUSD - afterKV.TotalCostUSD) * 100.0 / beforeKV.TotalCostUSD)
	}

	ttftSpeedup := 1.0
	if afterKV.TotalTTFTMs > 0 && beforeKV.TotalTTFTMs > 0 {
		ttftSpeedup = roundPct(beforeKV.TotalTTFTMs / afterKV.TotalTTFTMs)
	}

	res := &CompileResult{
		CapsuleID:          capsuleID,
		Branch:             branchName,
		OptLevel:           normOpt,
		Backend:            policy.Name,
		BeforeTokens:       beforeTokens,
		AfterTokens:        afterTokens,
		SavedTokens:        savedTokens,
		ReductionPct:       reductionPct,
		BeforeCacheHitRate: beforeKV.HitRate,
		AfterCacheHitRate:  afterKV.HitRate,
		BeforeCostUSD:      beforeKV.TotalCostUSD,
		AfterCostUSD:       afterKV.TotalCostUSD,
		SavingsPct:         savingsPct,
		BeforeTTFTMs:       beforeKV.TotalTTFTMs,
		AfterTTFTMs:        afterKV.TotalTTFTMs,
		TTFTSpeedup:        ttftSpeedup,
		PassesApplied:      EnabledPasses(normOpt),
		Diffs:              allDiffs,
		IRNodes:            []IRNode{},
		IREdges:            []IREdge{},
		PageDirectory:      orderedPages,
		OriginalTools:      []schema.ToolDef{},
		CompiledTools:      []schema.ToolDef{},
		OriginalMessages:   []schema.Message{},
		CompiledMessages:   []schema.Message{},
	}

	if len(beforeKV.Steps) > 0 {
		res.HeadBeforeTokens = beforeKV.Steps[len(beforeKV.Steps)-1].TotalTokens
	}
	if len(afterKV.Steps) > 0 {
		res.HeadAfterTokens = afterKV.Steps[len(afterKV.Steps)-1].TotalTokens
	}

	if headOrigSnap != nil {
		origClone := headOrigSnap.Clone()
		res.OriginalSystemPrompt = origClone.SystemPrompt
		if origClone.Tools != nil {
			res.OriginalTools = origClone.Tools
		}
		if origClone.Messages != nil {
			res.OriginalMessages = origClone.Messages
		}
	}
	if headArtifact != nil && headArtifact.Snapshot != nil {
		res.CompiledSystemPrompt = headArtifact.Snapshot.SystemPrompt
		if headArtifact.Snapshot.Tools != nil {
			res.CompiledTools = headArtifact.Snapshot.Tools
		}
		if headArtifact.Snapshot.Messages != nil {
			res.CompiledMessages = headArtifact.Snapshot.Messages
		}
		if headArtifact.IRNodes != nil {
			res.IRNodes = headArtifact.IRNodes
		}
		if headArtifact.IREdges != nil {
			res.IREdges = headArtifact.IREdges
		}
	}

	return res
}

func roundPct(val float64) float64 {
	return math.Round(val*100) / 100
}
