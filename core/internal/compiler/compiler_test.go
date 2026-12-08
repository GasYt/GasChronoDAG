package compiler

import (
	"fmt"
	"strings"
	"testing"

	"github.com/chronodag/chronodag/internal/kvcache"
	"github.com/chronodag/chronodag/pkg/schema"
)

// buildRealisticTroubledTrajectory 构造同时包含动态时间戳、MCP 工具乱序、重复大文件死读、
// 连续报错重试循环及早期冷块的多步真实故障轨迹，全方位检验 O0 -> O1 -> O2 -> O3 正交收益。
func buildRealisticTroubledTrajectory() []kvcache.SnapshotStep {
	staticGuide := strings.Repeat(
		"ChronoDAG Production Agent Rules: Preserve deterministic state transitions, validate JWT claims, and run unit tests before commit. ",
		38,
	)
	toolRead := schema.ToolDef{
		Name:        "read_file",
		Description: "Read full file content from workspace",
		Schema:      map[string]any{"type": "object", "required": []any{"path"}},
	}
	toolWrite := schema.ToolDef{
		Name:        "write_file",
		Description: "Overwrite file content in workspace",
		Schema:      map[string]any{"type": "object", "required": []any{"path", "content"}},
	}
	toolTest := schema.ToolDef{
		Name:        "go_test",
		Description: "Execute go test suite",
		Schema:      map[string]any{"type": "object", "required": []any{"pkg"}},
	}

	largeJWTFileV1 := "// File: internal/auth/jwt.go\npackage auth\n" + strings.Repeat(
		"func verifySignatureV1(tok string) error { /* legacy RSA-256 verification block */ return nil }\n",
		28,
	)
	largeJWTFileV2 := "// File: internal/auth/jwt.go\npackage auth\n" + strings.Repeat(
		"func verifySignatureV2(tok string, leeway int64) error { /* updated clock-skew safe check */ return nil }\n",
		24,
	)
	largeConfigDoc := "// File: internal/config/settings.go\npackage config\n" + strings.Repeat(
		"var DefaultIssuer = \"chronodag.internal.auth.v1\" // cold configuration entry\n",
		26,
	)
	verboseFailTrace1 := "--- FAIL: TestJWTClockSkew (0.04s)\n    jwt_test.go:48: AssertionError: token expired prematurely\n" +
		strings.Repeat("    goroutine 19 [running]: github.com/chronodag/auth.Verify(...)\n", 14) + "FAIL\tgithub.com/chronodag/auth\texit status 1"
	verboseFailTrace2 := "--- FAIL: TestJWTClockSkew (0.03s)\n    jwt_test.go:52: AssertionError: nil key pointer dereference\n" +
		strings.Repeat("    goroutine 22 [running]: github.com/chronodag/auth.ParseClaims(...)\n", 14) + "FAIL\tgithub.com/chronodag/auth\texit status 1"

	history := make([]schema.Message, 0, 20)
	steps := make([]kvcache.SnapshotStep, 0, 10)

	appendTurn := func(step int, msgs ...schema.Message) {
		history = append(history, msgs...)
		// 每步注入动态时间戳与交替乱序的 MCP 工具列表，模拟真实 KV 雪崩场景
		sys := fmt.Sprintf("Session_ID: 570ca331-eebb-4fef-a354-f9871266b1%02d\nCurrent_Time: 2026-12-08T02:15:%02dZ\n%s", step, step*4, staticGuide)
		var tools []schema.ToolDef
		if step%2 == 0 {
			tools = []schema.ToolDef{toolWrite, toolTest, toolRead}
		} else {
			tools = []schema.ToolDef{toolRead, toolWrite, toolTest}
		}

		msgCopy := make([]schema.Message, len(history))
		for i := range history {
			msgCopy[i] = history[i].Clone()
		}

		steps = append(steps, kvcache.SnapshotStep{
			NodeID: fmt.Sprintf("node-%02d", step),
			Step:   step,
			Label:  fmt.Sprintf("step-%02d", step),
			Snapshot: &schema.LLMSnapshot{
				Provider:     schema.ProviderAnthropic,
				Model:        "claude-sonnet-4",
				SystemPrompt: sys,
				Tools:        tools,
				Messages:     msgCopy,
			},
		})
	}

	appendTurn(1,
		schema.Message{Role: "user", Content: "Fix TestJWTClockSkew regression in internal/auth/jwt.go"},
		schema.Message{Role: "assistant", Content: "Reading internal/config/settings.go and internal/auth/jwt.go"},
		schema.Message{Role: "tool", ToolName: "read_file", Content: largeConfigDoc, Meta: map[string]string{"path": "internal/config/settings.go"}},
	)
	appendTurn(2,
		schema.Message{Role: "tool", ToolName: "read_file", Content: largeJWTFileV1, Meta: map[string]string{"path": "internal/auth/jwt.go"}},
	)
	appendTurn(3,
		schema.Message{Role: "assistant", Content: "Running go_test attempt 1 to reproduce failure"},
		schema.Message{Role: "tool", ToolName: "go_test", Content: verboseFailTrace1},
	)
	appendTurn(4,
		schema.Message{Role: "assistant", Content: "Retrying go_test attempt 2 with debug flags"},
		schema.Message{Role: "tool", ToolName: "go_test", Content: verboseFailTrace2},
	)
	appendTurn(5,
		schema.Message{Role: "assistant", Content: "Patching internal/auth/jwt.go with clock-skew leeway"},
		schema.Message{Role: "tool", ToolName: "write_file", Content: "wrote 1420 bytes to internal/auth/jwt.go", Meta: map[string]string{"path": "internal/auth/jwt.go"}},
	)
	appendTurn(6,
		schema.Message{Role: "assistant", Content: "Re-reading updated internal/auth/jwt.go to verify patch"},
		schema.Message{Role: "tool", ToolName: "read_file", Content: largeJWTFileV2, Meta: map[string]string{"path": "internal/auth/jwt.go"}},
	)
	appendTurn(7,
		schema.Message{Role: "assistant", Content: "Re-running unit tests after patch"},
		schema.Message{Role: "tool", ToolName: "go_test", Content: "PASS\nok  \tgithub.com/chronodag/auth\t0.018s"},
	)
	appendTurn(8,
		schema.Message{Role: "user", Content: "Now double-check edge cases for empty bearer token"},
		schema.Message{Role: "assistant", Content: "Checking bearer header guard in verifySignatureV2"},
	)

	return steps
}

func TestCompilerOptimizationProgressionAcrossPolicies(t *testing.T) {
	steps := buildRealisticTroubledTrajectory()

	for _, pol := range kvcache.AllPolicies() {
		r0 := CompileSteps("cap-cc", "main", steps, OptLevelO0, pol.Name)
		r1 := CompileSteps("cap-cc", "main", steps, OptLevelO1, pol.Name)
		r2 := CompileSteps("cap-cc", "main", steps, OptLevelO2, pol.Name)
		r3 := CompileSteps("cap-cc", "main", steps, OptLevelO3, pol.Name)

		// O0 基线：因每步动态 UUID + 时间戳注入首行，命中率应接近 0
		if r0.AfterCacheHitRate > 0.05 {
			t.Fatalf("[%s] expected O0 hit rate near 0 due to dynamic header, got %.4f", pol.Name, r0.AfterCacheHitRate)
		}

		// O1 CanonicalPrefixHoist：剥离时间戳并固定工具顺序后，KV 命中率与美元节省率必须显著跃升
		if r1.AfterCacheHitRate <= r0.BeforeCacheHitRate+0.50 {
			t.Fatalf("[%s] O1 failed to boost KV hit rate: before=%.4f after=%.4f", pol.Name, r1.BeforeCacheHitRate, r1.AfterCacheHitRate)
		}
		if r1.SavingsPct <= 20.0 {
			t.Fatalf("[%s] O1 expected >20%% cost savings, got %.2f%% (before=$%.6f after=$%.6f)",
				pol.Name, r1.SavingsPct, r1.BeforeCostUSD, r1.AfterCostUSD)
		}

		// O2 DeadReadElimination + FailedLoopFolding：在保持高命中率的同时大幅削减死读与报错栈 Token
		if r2.AfterTokens >= r1.AfterTokens || r2.ReductionPct <= 10.0 {
			t.Fatalf("[%s] O2 expected substantial token reduction over O1: O1=%d O2=%d (reduction=%.2f%%)",
				pol.Name, r1.AfterTokens, r2.AfterTokens, r2.ReductionPct)
		}

		// O3 VirtualPageSwap：进一步将早期冷配置块换出至虚拟页表，Token 数严格低于 O2
		if r3.AfterTokens >= r2.AfterTokens {
			t.Fatalf("[%s] O3 expected fewer active tokens than O2: O2=%d O3=%d", pol.Name, r2.AfterTokens, r3.AfterTokens)
		}
		if len(r3.PageDirectory) == 0 {
			t.Fatalf("[%s] O3 expected non-empty VirtualPage PageDirectory", pol.Name)
		}

		// 验证 IR 图与 Def-Use 依赖边完整性
		if len(r3.IRNodes) == 0 || len(r3.IREdges) == 0 {
			t.Fatalf("[%s] expected populated IRNodes (%d) and IREdges (%d)", pol.Name, len(r3.IRNodes), len(r3.IREdges))
		}
		if len(r3.Diffs) < 3 {
			t.Fatalf("[%s] expected diffs from O1/O2/O3 passes, got %d", pol.Name, len(r3.Diffs))
		}
	}
}

func TestIRClassificationAndTombstoneDeterminism(t *testing.T) {
	steps := buildRealisticTroubledTrajectory()
	res := CompileSteps("cap-ir", "main", steps, OptLevelO2, schema.ProviderAnthropic)

	kindsSeen := make(map[string]int)
	statusesSeen := make(map[string]int)
	for _, n := range res.IRNodes {
		kindsSeen[n.Kind]++
		statusesSeen[n.Status]++
	}

	for _, requiredKind := range []string{
		IRKindStaticSystem, IRKindToolSchema, IRKindFileRead,
		IRKindFileWrite, IRKindErrorTrace, IRKindReasoning, IRKindUserTurn,
	} {
		if kindsSeen[requiredKind] == 0 {
			t.Fatalf("missing required IR node kind %q in lifted IR graph: %+v", requiredKind, kindsSeen)
		}
	}

	if statusesSeen[IRStatusHoisted] == 0 || statusesSeen[IRStatusEliminated] == 0 || statusesSeen[IRStatusFolded] == 0 {
		t.Fatalf("expected hoisted, eliminated, and folded IR statuses in O2 result: %+v", statusesSeen)
	}

	// 验证编译后系统提示词已无原始时间戳且工具按字典序排列
	if strings.Contains(res.CompiledSystemPrompt, "2026-12-08") {
		t.Fatalf("expected volatile timestamp stripped from compiled system prompt: %s", res.CompiledSystemPrompt)
	}
	for i := 1; i < len(res.CompiledTools); i++ {
		if res.CompiledTools[i-1].Name > res.CompiledTools[i].Name {
			t.Fatalf("compiled tools not sorted lexicographically: %s > %s",
				res.CompiledTools[i-1].Name, res.CompiledTools[i].Name)
		}
	}
}
