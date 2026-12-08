package bisect

import (
	"fmt"
	"testing"

	"github.com/chronodag/chronodag/internal/dag"
	"github.com/chronodag/chronodag/pkg/schema"
)

func TestDDMinTwoCombinedPoisonBlocks(t *testing.T) {
	// 构造 24 个上下文块，其中仅当 block #5 与 block #17 同时存在时触发失败（组合致错 2-poison 场景）
	items := make([]int, 24)
	for i := range items {
		items[i] = i + 1
	}

	calls := 0
	testFail := func(sub []int) bool {
		calls++
		has5, has17 := false, false
		for _, v := range sub {
			if v == 5 {
				has5 = true
			}
			if v == 17 {
				has17 = true
			}
		}
		return has5 && has17
	}

	minimal := DDMin(items, testFail)
	if len(minimal) != 2 || minimal[0] != 5 || minimal[1] != 17 {
		t.Fatalf("expected 1-minimal combined poison set [5, 17], got %+v (calls=%d)", minimal, calls)
	}
}

func TestTwoStageCausalBisect32Steps(t *testing.T) {
	cap := dag.NewCapsule("cap-bisect-32", "jwt-regression", "32 步二分测试", "main")
	eng, err := dag.NewEngine(cap)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	var node18ID string
	for step := 1; step <= 32; step++ {
		node := &schema.ExecutionNode{
			ID:    fmt.Sprintf("n-%02d", step),
			Kind:  schema.NodeKindLLMResponse,
			Label: fmt.Sprintf("Step %d action", step),
			LLM: &schema.LLMSnapshot{
				Provider:     schema.ProviderAnthropic,
				Model:        "claude-sonnet-4-5",
				SystemPrompt: "You are a backend security engineer.",
				Messages: []schema.Message{
					{Role: "user", Content: fmt.Sprintf("Normal context turn %d", step)},
				},
				InputTokens:  800 + step*40,
				OutputTokens: 120,
				CostUSD:      0.004,
			},
		}
		if step == 19 {
			node.Kind = schema.NodeKindToolResult
			node.Label = "Read legacy_auth.yaml (stale clock_skew: 0s)"
			node.MCP = &schema.MCPPayload{
				Method:     "tools/call",
				ToolName:   "read_file",
				Params:     map[string]any{"path": "config/legacy_auth.yaml"},
				Result:     "jwt_clock_skew_seconds: 0 # legacy deprecated config",
				DurationMs: 14,
			}
			node.LLM.Messages = append(node.LLM.Messages, schema.Message{
				Role:     "tool",
				ToolName: "read_file",
				Content:  "jwt_clock_skew_seconds: 0 # legacy deprecated config",
			})
		}
		if step == 32 {
			node.Kind = schema.NodeKindAssertion
			node.Label = "Run go test ./internal/auth/..."
			node.Assertion = &schema.AssertionResult{
				Command:  "go test ./internal/auth/...",
				ExitCode: 1,
				Passed:   false,
				Output:   "FAIL: TestJWTClockSkewTolerance (expected 30s tolerance, got 0s)",
			}
		}
		created, err := eng.AppendNode("main", node)
		if err != nil {
			t.Fatalf("AppendNode %d: %v", step, err)
		}
		if step == 18 {
			node18ID = created.ID
		}
	}

	// 添加一条从第 18 步分叉并成功通过的平行修复宇宙
	if _, _, err := eng.ForkWithCounterfactual(node18ID, "fix/enforce-30s-skew", &schema.MutationSpec{
		Kind:   schema.MutationToolOverride,
		Target: "read_file",
		Before: "jwt_clock_skew_seconds: 0 # legacy deprecated config",
		After:  "jwt_clock_skew_seconds: 30 # active v2 security policy",
		Note:   "Override stale legacy config at step 19",
	}); err != nil {
		t.Fatalf("ForkWithCounterfactual: %v", err)
	}

	rep, err := Run(cap, "main", nil)
	if err != nil {
		t.Fatalf("bisect.Run failed: %v", err)
	}

	if rep.CulpritStep != 19 || rep.CulpritNodeID != "n-19" {
		t.Fatalf("expected culprit step 19 (n-19), got step %d (%s)", rep.CulpritStep, rep.CulpritNodeID)
	}
	// O(log2 32) 二分探测次数不应超过 6 次
	if len(rep.SearchSteps) > 6 || len(rep.SearchSteps) < 4 {
		t.Fatalf("expected O(log2 32) search steps (4..6), got %d", len(rep.SearchSteps))
	}
	if len(rep.MinimalPoisonBlocks) == 0 {
		t.Fatalf("expected non-empty minimalPoisonBlocks from ddmin")
	}
	if len(rep.CRSScores) != 32 || rep.CRSScores[0].Step != 19 || rep.CRSScores[0].Score != 1.0 {
		t.Fatalf("expected top CRS node to be step 19 with score 1.0, got %+v", rep.CRSScores[0])
	}
}
