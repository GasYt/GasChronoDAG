package kvcache

import (
	"fmt"
	"strings"
	"testing"

	"github.com/chronodag/chronodag/pkg/schema"
)

func makeLargeStaticText(repeats int) string {
	unit := "You are ChronoDAG deterministic engineering assistant verifying Go systems code, Merkle trees, and KV-Cache prefix alignment. "
	return strings.Repeat(unit, repeats)
}

func TestTokenizerByteContinuityAndDeterminism(t *testing.T) {
	sample := "System Timestamp: 2026-12-08T01:16:08Z\nfunc AnalyzeBranch(c *Capsule) error {\n\t// 中文注释测试 UTF-8 安全切分\n\treturn nil\n}\n"
	toks1 := Tokenize(sample)
	toks2 := Tokenize(sample)

	if len(toks1) == 0 {
		t.Fatalf("expected non-empty token slice")
	}
	if len(toks1) != len(toks2) {
		t.Fatalf("tokenizer non-deterministic: %d vs %d", len(toks1), len(toks2))
	}

	var reconstructed strings.Builder
	expectedByte := 0
	for i, tok := range toks1 {
		if tok.ID != toks2[i].ID || tok.Text != toks2[i].Text {
			t.Fatalf("token %d mismatch across runs", i)
		}
		if tok.ByteStart != expectedByte {
			t.Fatalf("token %d byte continuity broken: got start=%d, want=%d", i, tok.ByteStart, expectedByte)
		}
		if tok.ByteEnd <= tok.ByteStart {
			t.Fatalf("token %d invalid range [%d, %d)", i, tok.ByteStart, tok.ByteEnd)
		}
		reconstructed.WriteString(tok.Text)
		expectedByte = tok.ByteEnd
	}
	if expectedByte != len(sample) || reconstructed.String() != sample {
		t.Fatalf("reconstructed text mismatch: len=%d want=%d", expectedByte, len(sample))
	}
}

func TestAllFourPoliciesHealthyPrefixHits(t *testing.T) {
	sys := makeLargeStaticText(45) // > 1200 tokens，跨越全部 4 种策略的最小缓存门槛
	tools := []schema.ToolDef{
		{Name: "read_file", Description: "Read workspace file", Schema: map[string]any{"type": "object", "required": []any{"path"}}},
		{Name: "write_file", Description: "Write workspace file", Schema: map[string]any{"type": "object", "required": []any{"path", "content"}}},
	}

	steps := []SnapshotStep{
		{
			NodeID: "n1",
			Step:   1,
			Label:  "turn-1",
			Snapshot: &schema.LLMSnapshot{
				SystemPrompt: sys,
				Tools:        tools,
				Messages: []schema.Message{
					{Role: "user", Content: "Inspect auth middleware"},
				},
			},
		},
		{
			NodeID: "n2",
			Step:   2,
			Label:  "turn-2",
			Snapshot: &schema.LLMSnapshot{
				SystemPrompt: sys,
				Tools:        tools,
				Messages: []schema.Message{
					{Role: "user", Content: "Inspect auth middleware"},
					{Role: "assistant", Content: "Calling read_file on auth/jwt.go"},
					{Role: "tool", ToolName: "read_file", Content: "package auth\nfunc VerifyJWT() bool { return true }"},
				},
			},
		},
	}

	for _, pol := range AllPolicies() {
		rep := AnalyzeSteps("cap-healthy", "main", steps, pol.Name)
		if len(rep.Steps) != 2 {
			t.Fatalf("[%s] expected 2 steps, got %d", pol.Name, len(rep.Steps))
		}
		if rep.Steps[0].HitTokens != 0 {
			t.Fatalf("[%s] cold step 0 should have 0 hit tokens, got %d", pol.Name, rep.Steps[0].HitTokens)
		}
		if rep.Steps[1].HitTokens < pol.MinPrefixTokens {
			t.Fatalf("[%s] step 1 expected cache hit >= %d, got %d", pol.Name, pol.MinPrefixTokens, rep.Steps[1].HitTokens)
		}
		if rep.Steps[1].HitTokens%pol.BlockSizeTokens != 0 {
			t.Fatalf("[%s] hit tokens %d not aligned to block size %d", pol.Name, rep.Steps[1].HitTokens, pol.BlockSizeTokens)
		}
		if len(rep.BustEvents) != 0 {
			t.Fatalf("[%s] expected 0 bust events on healthy append-only trace, got %+v", pol.Name, rep.BustEvents)
		}
	}
}

func TestDeepSeekPolicyAlignmentAndDiscount(t *testing.T) {
	pol := GetPolicy(schema.ProviderDeepSeek)
	if pol.Name != "deepseek" || pol.BlockSizeTokens != 64 || pol.MinPrefixTokens != 64 || pol.MaxCachedBlocks != 4096 {
		t.Fatalf("unexpected deepseek policy parameters: %+v", pol)
	}
	if pol.InputUSDPer1M != 0.28 || pol.CacheReadUSDPer1M != 0.028 || pol.CacheWriteUSDPer1M != 0.28 ||
		pol.PrefillTokensPerMs != 24.0 || pol.BaseLatencyMs != 36.0 {
		t.Fatalf("unexpected deepseek pricing/latency parameters: %+v", pol)
	}
	if len(AllPolicies()) != 5 {
		t.Fatalf("expected 5 policies in AllPolicies(), got %d", len(AllPolicies()))
	}

	// 验证中等长度前缀（约 250 tokens，远小于 1024）在 DeepSeek 64-tok 策略下即可命中并获得 90% 读折扣
	medSys := makeLargeStaticText(8)
	steps := []SnapshotStep{
		{
			NodeID: "ds-1", Step: 1,
			Snapshot: &schema.LLMSnapshot{
				Provider:     schema.ProviderDeepSeek,
				Model:        "deepseek-chat",
				SystemPrompt: medSys,
				Messages:     []schema.Message{{Role: "user", Content: "Analyze query plan"}},
			},
		},
		{
			NodeID: "ds-2", Step: 2,
			Snapshot: &schema.LLMSnapshot{
				Provider:     schema.ProviderDeepSeek,
				Model:        "deepseek-chat",
				SystemPrompt: medSys,
				Messages: []schema.Message{
					{Role: "user", Content: "Analyze query plan"},
					{Role: "assistant", Content: "Checking index scan cost"},
				},
			},
		},
	}
	rep := AnalyzeSteps("cap-ds", "main", steps, schema.ProviderDeepSeek)
	if rep.Steps[1].HitTokens < 64 || rep.Steps[1].HitTokens%64 != 0 {
		t.Fatalf("expected 64-token aligned hit on DeepSeek medium prompt, got hitTokens=%d", rep.Steps[1].HitTokens)
	}
	if rep.Steps[1].ActualCostUSD >= pol.ComputeStepCost(rep.Steps[1].TotalTokens, 0) {
		t.Fatalf("expected 90%% cache read discount to lower DeepSeek cost")
	}
}

func TestBustRootCausesDetection(t *testing.T) {
	baseBody := makeLargeStaticText(42)
	toolA := schema.ToolDef{Name: "alpha_search", Description: "Search codebase", Schema: map[string]any{"type": "object"}}
	toolB := schema.ToolDef{Name: "beta_exec", Description: "Execute tests", Schema: map[string]any{"type": "object"}}

	// 1. DYNAMIC_TIMESTAMP 根因检测
	tsSteps := []SnapshotStep{
		{
			NodeID: "ts-1", Step: 1,
			Snapshot: &schema.LLMSnapshot{
				SystemPrompt: "Current_Time: 2026-12-08T01:00:01Z\n" + baseBody,
				Tools:        []schema.ToolDef{toolA, toolB},
				Messages:     []schema.Message{{Role: "user", Content: "Run checks"}},
			},
		},
		{
			NodeID: "ts-2", Step: 2,
			Snapshot: &schema.LLMSnapshot{
				SystemPrompt: "Current_Time: 2026-12-08T01:00:09Z\n" + baseBody,
				Tools:        []schema.ToolDef{toolA, toolB},
				Messages:     []schema.Message{{Role: "user", Content: "Run checks"}, {Role: "assistant", Content: "Running"}},
			},
		},
	}
	tsRep := AnalyzeSteps("cap-ts", "main", tsSteps, schema.ProviderAnthropic)
	if len(tsRep.BustEvents) != 1 || tsRep.BustEvents[0].RootCause != RootCauseDynamicTimestamp {
		t.Fatalf("expected DYNAMIC_TIMESTAMP bust, got %+v", tsRep.BustEvents)
	}
	if tsRep.BustEvents[0].CulpritSection != "system" || tsRep.WastedUSD <= 0 || tsRep.ExtraTTFTMs <= 0 {
		t.Fatalf("unexpected bust metrics for DYNAMIC_TIMESTAMP: %+v, wasted=%f, ttft=%f",
			tsRep.BustEvents[0], tsRep.WastedUSD, tsRep.ExtraTTFTMs)
	}

	// 2. TOOL_SCHEMA_REORDER 根因检测
	toolSteps := []SnapshotStep{
		{
			NodeID: "tr-1", Step: 1,
			Snapshot: &schema.LLMSnapshot{
				SystemPrompt: baseBody,
				Tools:        []schema.ToolDef{toolA, toolB},
				Messages:     []schema.Message{{Role: "user", Content: "Check tools"}},
			},
		},
		{
			NodeID: "tr-2", Step: 2,
			Snapshot: &schema.LLMSnapshot{
				SystemPrompt: baseBody,
				Tools:        []schema.ToolDef{toolB, toolA}, // MCP 工具乱序
				Messages:     []schema.Message{{Role: "user", Content: "Check tools"}, {Role: "assistant", Content: "Done"}},
			},
		},
	}
	toolRep := AnalyzeSteps("cap-tools", "main", toolSteps, schema.ProviderOpenAI)
	if len(toolRep.BustEvents) != 1 || toolRep.BustEvents[0].RootCause != RootCauseToolSchemaReorder {
		t.Fatalf("expected TOOL_SCHEMA_REORDER bust, got %+v", toolRep.BustEvents)
	}
	if toolRep.BustEvents[0].CulpritSection != "tools" {
		t.Fatalf("expected culpritSection='tools', got %q", toolRep.BustEvents[0].CulpritSection)
	}

	// 3. MID_HISTORY_EDIT 根因检测
	editSteps := []SnapshotStep{
		{
			NodeID: "ed-1", Step: 1,
			Snapshot: &schema.LLMSnapshot{
				SystemPrompt: baseBody,
				Messages: []schema.Message{
					{Role: "user", Content: "Read main.go and summarize"},
					{Role: "assistant", Content: "Original summary v1 with full details"},
				},
			},
		},
		{
			NodeID: "ed-2", Step: 2,
			Snapshot: &schema.LLMSnapshot{
				SystemPrompt: baseBody,
				Messages: []schema.Message{
					{Role: "user", Content: "Read main.go and summarize"},
					{Role: "assistant", Content: "TRUNCATED_SUMMARY_MUTATED_IN_PLACE"},
					{Role: "user", Content: "Now write tests"},
				},
			},
		},
	}
	editRep := AnalyzeSteps("cap-edit", "main", editSteps, schema.ProviderGemini)
	if len(editRep.BustEvents) != 1 || editRep.BustEvents[0].RootCause != RootCauseMidHistoryEdit {
		t.Fatalf("expected MID_HISTORY_EDIT bust, got %+v", editRep.BustEvents)
	}
	if editRep.BustEvents[0].CulpritSection != "messages[1]" {
		t.Fatalf("expected culpritSection='messages[1]', got %q", editRep.BustEvents[0].CulpritSection)
	}

	// 4. BELOW_MIN_THRESHOLD 根因检测（短 Prompt < 1024 tokens 在 OpenAI 策略下无法命中）
	shortSteps := []SnapshotStep{
		{
			NodeID: "sh-1", Step: 1,
			Snapshot: &schema.LLMSnapshot{
				SystemPrompt: "Short assistant prompt.",
				Messages:     []schema.Message{{Role: "user", Content: "Hello"}},
			},
		},
		{
			NodeID: "sh-2", Step: 2,
			Snapshot: &schema.LLMSnapshot{
				SystemPrompt: "Short assistant prompt.",
				Messages:     []schema.Message{{Role: "user", Content: "Hello"}, {Role: "assistant", Content: "Hi there!"}},
			},
		},
	}
	shortRep := AnalyzeSteps("cap-short", "main", shortSteps, schema.ProviderOpenAI)
	if len(shortRep.BustEvents) != 1 || shortRep.BustEvents[0].RootCause != RootCauseBelowMinThreshold {
		t.Fatalf("expected BELOW_MIN_THRESHOLD bust, got %+v", shortRep.BustEvents)
	}

	// 5. CACHE_EVICTION 根因检测（vLLM 384 块池被多轮分叉前缀冲刷后重访早期前缀）
	evictSteps := make([]SnapshotStep, 0, 14)
	targetPrefix := makeLargeStaticText(24) // ~750 tokens (~46 blocks)
	evictSteps = append(evictSteps, SnapshotStep{
		NodeID: "ev-0", Step: 1,
		Snapshot: &schema.LLMSnapshot{
			SystemPrompt: targetPrefix,
			Messages:     []schema.Message{{Role: "user", Content: "Initial cached task A"}},
		},
	})
	// 插入 12 轮完全不同的大体积前缀以填满并驱逐 vLLM 的 384 个 KV 块
	for i := 1; i <= 12; i++ {
		distinct := strings.Repeat(fmt.Sprintf("Distinct_Tenant_Request_%02d_Payload_Block_Data ", i), 95)
		evictSteps = append(evictSteps, SnapshotStep{
			NodeID: fmt.Sprintf("ev-%d", i), Step: i + 1,
			Snapshot: &schema.LLMSnapshot{
				SystemPrompt: distinct,
				Messages:     []schema.Message{{Role: "user", Content: fmt.Sprintf("Noise step %d", i)}},
			},
		})
	}
	// 第 14 步重新使用第 1 步的相同前缀，应精确命中幽灵节点并归因为 CACHE_EVICTION
	evictSteps = append(evictSteps, SnapshotStep{
		NodeID: "ev-return", Step: 14,
		Snapshot: &schema.LLMSnapshot{
			SystemPrompt: targetPrefix,
			Messages: []schema.Message{
				{Role: "user", Content: "Initial cached task A"},
				{Role: "assistant", Content: "Resuming task A after pool pressure"},
			},
		},
	})
	evictRep := AnalyzeSteps("cap-evict", "main", evictSteps, schema.ProviderVLLM)
	if evictRep.EvictionCount == 0 {
		t.Fatalf("expected vLLM block pool evictions > 0, got 0")
	}
	lastStepBusts := evictRep.Steps[len(evictRep.Steps)-1].BustEvents
	if len(lastStepBusts) != 1 || lastStepBusts[0].RootCause != RootCauseCacheEviction {
		t.Fatalf("expected final step rootCause=CACHE_EVICTION, got %+v", lastStepBusts)
	}
}
