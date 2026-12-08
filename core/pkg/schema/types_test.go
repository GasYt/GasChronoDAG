package schema

import (
	"encoding/json"
	"testing"
	"time"
)

func TestCapsuleJSONRoundTripAndClone(t *testing.T) {
	now := time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC)
	orig := &Capsule{
		Version:       CapsuleVersionV1,
		ID:            "cap-001",
		Name:          "test-capsule",
		Description:   "单元测试胶囊",
		CreatedAt:     now,
		RootNodeID:    "node-1",
		DefaultBranch: "main",
		Branches: map[string]*Branch{
			"main": {
				Name:       "main",
				HeadNodeID: "node-1",
				Status:     BranchStatusPassed,
				Summary:    "主分支",
			},
		},
		Nodes: map[string]*ExecutionNode{
			"node-1": {
				ID:         "node-1",
				Branch:     "main",
				Step:       1,
				Timestamp:  now,
				Kind:       NodeKindLLMResponse,
				Label:      "step-1",
				FSTreeHash: "abc123",
				LLM: &LLMSnapshot{
					Provider:     ProviderAnthropic,
					Model:        "claude-sonnet-4-5",
					SystemPrompt: "You are an engineer.",
					Tools: []ToolDef{
						{Name: "read_file", Description: "Read file", Schema: map[string]any{"type": "object"}},
					},
					Messages: []Message{
						{Role: "user", Content: "Fix bug", Meta: map[string]string{"turn": "1"}},
					},
					ResponseText: "Let me inspect.",
					ToolCalls: []ToolCall{
						{ID: "tc-1", Name: "read_file", Arguments: `{"path":"main.go"}`},
					},
					InputTokens:  1200,
					OutputTokens: 150,
					CachedTokens: 1000,
					LatencyMs:    420,
					TTFTMs:       85,
					CostUSD:      0.0045,
				},
				MCP: &MCPPayload{
					Method:     "tools/call",
					ToolName:   "read_file",
					Params:     map[string]any{"path": "main.go"},
					Result:     "package main",
					DurationMs: 12,
				},
				Assertion: &AssertionResult{
					Command:  "go test ./...",
					ExitCode: 0,
					Passed:   true,
					Output:   "ok",
				},
				Mutation: &MutationSpec{
					Kind:   MutationPromptEdit,
					Target: "system",
					Before: "old",
					After:  "new",
					Note:   "fix prompt",
				},
			},
		},
		Blobs: map[string][]byte{
			"deadbeef": []byte("hello world"),
		},
	}

	raw, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var decoded Capsule
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if decoded.ID != orig.ID || decoded.TotalCostUSD() != 0.0045 {
		t.Fatalf("unexpected decoded capsule: id=%s cost=%f", decoded.ID, decoded.TotalCostUSD())
	}

	// 验证深拷贝隔离性
	clonedNode := orig.Nodes["node-1"].Clone()
	clonedNode.LLM.Messages[0].Content = "Mutated"
	clonedNode.LLM.Messages[0].Meta["turn"] = "99"
	if orig.Nodes["node-1"].LLM.Messages[0].Content != "Fix bug" {
		t.Fatalf("Clone did not isolate Messages slice")
	}
	if orig.Nodes["node-1"].LLM.Messages[0].Meta["turn"] != "1" {
		t.Fatalf("Clone did not isolate Message.Meta map")
	}
}
