package dag

import (
	"testing"

	"github.com/chronodag/chronodag/internal/cas"
	"github.com/chronodag/chronodag/internal/merkle"
	"github.com/chronodag/chronodag/pkg/schema"
)

func TestDAGEngineTimelineForkAndDiff(t *testing.T) {
	store := cas.NewMemoryStore(true)
	treeV1, err := merkle.SnapshotVirtual(store, map[string][]byte{
		"auth.go": []byte("package auth\nconst Skew = 0\n"),
	})
	if err != nil {
		t.Fatalf("SnapshotVirtual v1: %v", err)
	}
	treeBad, err := merkle.SnapshotVirtual(store, map[string][]byte{
		"auth.go": []byte("package auth\nconst Skew = -999 // broken\n"),
	})
	if err != nil {
		t.Fatalf("SnapshotVirtual bad: %v", err)
	}
	treeFix, err := merkle.SnapshotVirtual(store, map[string][]byte{
		"auth.go": []byte("package auth\nconst Skew = 30 // fixed 30s tolerance\n"),
	})
	if err != nil {
		t.Fatalf("SnapshotVirtual fix: %v", err)
	}

	cap := NewCapsule("cap-dag-test", "dag-test", "DAG 测试", "main")
	eng, err := NewEngine(cap)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	n1, err := eng.AppendNode("main", &schema.ExecutionNode{
		ID:         "n1",
		Kind:       schema.NodeKindFSCheckpoint,
		Label:      "Init workspace",
		FSTreeHash: treeV1,
	})
	if err != nil {
		t.Fatalf("AppendNode n1: %v", err)
	}
	n2, err := eng.AppendNode("main", &schema.ExecutionNode{
		ID:    "n2",
		Kind:  schema.NodeKindLLMResponse,
		Label: "Read legacy config",
		LLM: &schema.LLMSnapshot{
			Provider:     schema.ProviderAnthropic,
			Model:        "claude-sonnet-4-5",
			SystemPrompt: "Legacy skew=0",
			Messages:     []schema.Message{{Role: "user", Content: "Fix JWT"}},
			InputTokens:  500,
			OutputTokens: 100,
			CostUSD:      0.003,
		},
	})
	if err != nil {
		t.Fatalf("AppendNode n2: %v", err)
	}
	_, err = eng.AppendNode("main", &schema.ExecutionNode{
		ID:         "n3",
		Kind:       schema.NodeKindAssertion,
		Label:      "Run go test (failed)",
		FSTreeHash: treeBad,
		Assertion: &schema.AssertionResult{
			Command:  "go test ./...",
			ExitCode: 1,
			Passed:   false,
			Output:   "FAIL: token expired due to clock skew",
		},
	})
	if err != nil {
		t.Fatalf("AppendNode n3: %v", err)
	}

	if cap.RootNodeID != n1.ID {
		t.Fatalf("expected RootNodeID=%s, got %s", n1.ID, cap.RootNodeID)
	}
	if cap.Branches["main"].Status != schema.BranchStatusFailed {
		t.Fatalf("expected main status failed, got %s", cap.Branches["main"].Status)
	}

	// 从 n2 分叉平行宇宙并手工追加修复节点
	_, err = eng.Fork(n2.ID, "fix/manual", &schema.MutationSpec{
		Kind:   schema.MutationPromptEdit,
		Target: "system",
		Before: "Legacy skew=0",
		After:  "Use 30s clock skew tolerance",
	})
	if err != nil {
		t.Fatalf("Fork fix/manual: %v", err)
	}
	_, err = eng.AppendNode("fix/manual", &schema.ExecutionNode{
		ID:         "fix-n3",
		Kind:       schema.NodeKindAssertion,
		Label:      "Apply 30s skew & pass tests",
		FSTreeHash: treeFix,
		LLM: &schema.LLMSnapshot{
			Provider:     schema.ProviderAnthropic,
			Model:        "claude-sonnet-4-5",
			InputTokens:  400,
			OutputTokens: 80,
			CostUSD:      0.002,
		},
		Assertion: &schema.AssertionResult{
			Command:  "go test ./...",
			ExitCode: 0,
			Passed:   true,
			Output:   "PASS",
		},
	})
	if err != nil {
		t.Fatalf("AppendNode fix-n3: %v", err)
	}

	tlFix, err := eng.Timeline("fix/manual")
	if err != nil || len(tlFix) != 3 {
		t.Fatalf("expected timeline len 3, got %d (err=%v)", len(tlFix), err)
	}
	if tlFix[0].ID != "n1" || tlFix[1].ID != "n2" || tlFix[2].ID != "fix-n3" {
		t.Fatalf("unexpected fix timeline order: %s -> %s -> %s", tlFix[0].ID, tlFix[1].ID, tlFix[2].ID)
	}

	excl, err := eng.BranchExclusiveNodes("fix/manual")
	if err != nil || len(excl) != 1 || excl[0].ID != "fix-n3" {
		t.Fatalf("unexpected exclusive nodes: %+v (err=%v)", excl, err)
	}

	diffRep, err := eng.ComputeBranchDiff(store, "main", "fix/manual")
	if err != nil {
		t.Fatalf("ComputeBranchDiff: %v", err)
	}
	if diffRep.LCANodeID != "n2" || diffRep.ForkStep != 2 {
		t.Fatalf("expected LCA n2 at step 2, got %s step %d", diffRep.LCANodeID, diffRep.ForkStep)
	}
	if len(diffRep.FSDiffs) != 1 || diffRep.FSDiffs[0].Path != "auth.go" {
		t.Fatalf("expected 1 FS diff on auth.go, got %+v", diffRep.FSDiffs)
	}

	// 测试离线反事实推演 ForkWithCounterfactual
	autoBr, derived, err := eng.ForkWithCounterfactual(n2.ID, "fix/auto-counterfactual", &schema.MutationSpec{
		Kind:   schema.MutationPromptEdit,
		Target: "system",
		Before: "Legacy skew=0",
		After:  "Enforce 30s clock skew",
	})
	if err != nil {
		t.Fatalf("ForkWithCounterfactual: %v", err)
	}
	if autoBr.Status != schema.BranchStatusPassed || len(derived) != 1 {
		t.Fatalf("expected counterfactual branch to pass with 1 derived node, got status=%s len=%d", autoBr.Status, len(derived))
	}
}
