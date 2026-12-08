package main

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/chronodag/chronodag/examples/fixtures"
	"github.com/chronodag/chronodag/internal/atrace"
	"github.com/chronodag/chronodag/internal/cas"
	"github.com/chronodag/chronodag/internal/merkle"
	"github.com/chronodag/chronodag/pkg/schema"
)

func buildTestAtraceBase64(t *testing.T) string {
	t.Helper()
	store := cas.NewMemoryStore(false)

	h1, err := merkle.SnapshotVirtual(store, map[string][]byte{
		"internal/auth/jwt.go": []byte("package auth\nfunc Verify(tok string) bool { return tok != \"\" }\n"),
		"README.md":            []byte("# Demo\n"),
	})
	if err != nil {
		t.Fatalf("SnapshotVirtual h1 failed: %v", err)
	}
	h2, err := merkle.SnapshotVirtual(store, map[string][]byte{
		"internal/auth/jwt.go": []byte("package auth\nfunc Verify(tok string) bool { return false /* stale regression */ }\n"),
		"README.md":            []byte("# Demo\n"),
	})
	if err != nil {
		t.Fatalf("SnapshotVirtual h2 failed: %v", err)
	}

	blobs, err := store.ExportBlobs()
	if err != nil {
		t.Fatalf("ExportBlobs failed: %v", err)
	}

	staticSys := strings.Repeat("ChronoDAG deterministic verification prompt for JWT auth debugging. ", 68)
	now := time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC)

	capObj := &schema.Capsule{
		Version:       schema.CapsuleVersionV1,
		ID:            "wasm-smoke-cap",
		Name:          "WASM Smoke Capsule",
		Description:   "End-to-end test capsule for all 7 window.ChronoDAG methods",
		CreatedAt:     now,
		RootNodeID:    "n1",
		DefaultBranch: "main",
		Branches: map[string]*schema.Branch{
			"main": {
				Name:       "main",
				HeadNodeID: "n3",
				Status:     schema.BranchStatusFailed,
				Summary:    "Failed JWT regression",
			},
		},
		Nodes: map[string]*schema.ExecutionNode{
			"n1": {
				ID: "n1", Branch: "main", Step: 1, Timestamp: now,
				Kind: schema.NodeKindLLMResponse, Label: "Read JWT file", FSTreeHash: h1,
				LLM: &schema.LLMSnapshot{
					Provider:     schema.ProviderAnthropic,
					Model:        "claude-sonnet-4",
					SystemPrompt: "Current_Time: 2026-12-08T01:00:01Z\n" + staticSys,
					Tools: []schema.ToolDef{
						{Name: "write_file", Description: "write"},
						{Name: "read_file", Description: "read"},
					},
					Messages: []schema.Message{
						{Role: "user", Content: "Fix auth/jwt.go"},
						{Role: "tool", ToolName: "read_file", Content: strings.Repeat("func oldJWT() {}\n", 25), Meta: map[string]string{"path": "internal/auth/jwt.go"}},
					},
					CostUSD: 0.012,
				},
			},
			"n2": {
				ID: "n2", ParentID: "n1", Branch: "main", Step: 2, Timestamp: now.Add(2 * time.Second),
				Kind: schema.NodeKindLLMResponse, Label: "Apply broken patch", FSTreeHash: h2,
				LLM: &schema.LLMSnapshot{
					Provider:     schema.ProviderAnthropic,
					Model:        "claude-sonnet-4",
					SystemPrompt: "Current_Time: 2026-12-08T01:00:03Z\n" + staticSys,
					Tools: []schema.ToolDef{
						{Name: "read_file", Description: "read"},
						{Name: "write_file", Description: "write"},
					},
					Messages: []schema.Message{
						{Role: "user", Content: "Fix auth/jwt.go"},
						{Role: "tool", ToolName: "read_file", Content: strings.Repeat("func oldJWT() {}\n", 25), Meta: map[string]string{"path": "internal/auth/jwt.go"}},
						{Role: "tool", ToolName: "write_file", Content: "patched internal/auth/jwt.go with stale regression", Meta: map[string]string{"path": "internal/auth/jwt.go"}},
					},
					CostUSD: 0.018,
				},
			},
			"n3": {
				ID: "n3", ParentID: "n2", Branch: "main", Step: 3, Timestamp: now.Add(4 * time.Second),
				Kind: schema.NodeKindAssertion, Label: "go test ./internal/auth", FSTreeHash: h2,
				Assertion: &schema.AssertionResult{
					Command:  "go test ./internal/auth",
					ExitCode: 1,
					Passed:   false,
					Output:   "--- FAIL: TestVerifyJWT (0.01s)\n    stale regression detected",
				},
			},
		},
		Blobs: blobs,
	}

	raw, err := atrace.Encode(capObj)
	if err != nil {
		t.Fatalf("atrace.Encode failed: %v", err)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

func decodeEnvelope(t *testing.T, raw string) map[string]any {
	t.Helper()
	var env map[string]any
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatalf("invalid JSON envelope: %v\nraw=%s", err, raw)
	}
	if okVal, _ := env["ok"].(bool); !okVal {
		t.Fatalf("expected ok=true, got envelope: %s", raw)
	}
	return env
}

func TestAllSevenWASMBridgeMethods(t *testing.T) {
	b := NewBridge()
	b64 := buildTestAtraceBase64(t)

	// 1. loadCapsule
	env1 := decodeEnvelope(t, b.LoadCapsule(b64))
	data1 := env1["data"].(map[string]any)
	capID := data1["id"].(string)
	if capID != "wasm-smoke-cap" {
		t.Fatalf("unexpected capsule id: %q", capID)
	}

	// 2. getDAG
	env2 := decodeEnvelope(t, b.GetDAG(capID))
	data2 := env2["data"].(map[string]any)
	fsTrees := data2["fsTrees"].(map[string]any)
	if len(fsTrees) < 2 {
		t.Fatalf("expected fsTrees populated for nodes, got %d", len(fsTrees))
	}

	// 3. diffFS
	env3 := decodeEnvelope(t, b.DiffFS(capID, "n1", "n2"))
	diffs := env3["data"].([]any)
	if len(diffs) != 1 {
		t.Fatalf("expected 1 modified file between n1 and n2, got %d", len(diffs))
	}

	// 4. analyzeKVCache
	env4 := decodeEnvelope(t, b.AnalyzeKVCache(capID, "main", "anthropic"))
	kvData := env4["data"].(map[string]any)
	if len(kvData["bustEvents"].([]any)) == 0 {
		t.Fatalf("expected KV bust event due to dynamic timestamp, got 0")
	}

	// 5. compileContext
	env5 := decodeEnvelope(t, b.CompileContext(capID, "main", "O2", "anthropic"))
	ccData := env5["data"].(map[string]any)
	if ccData["afterCacheHitRate"].(float64) <= ccData["beforeCacheHitRate"].(float64) {
		t.Fatalf("expected O2 compilation to improve hit rate: %+v", ccData)
	}

	// 6. runCausalBisect
	env6 := decodeEnvelope(t, b.RunCausalBisect(capID, "main"))
	biData := env6["data"].(map[string]any)
	if biData["culpritNodeID"].(string) == "" {
		t.Fatalf("expected non-empty culpritNodeID from bisect")
	}

	// 7. forkBranch (with context_compile mutation)
	mutJSON := `{"kind":"context_compile","target":"all","after":"O2","note":"Fork with O2 compilation"}`
	env7 := decodeEnvelope(t, b.ForkBranch(capID, "n1", "fix-o2", mutJSON))
	dagAfterFork := env7["data"].(map[string]any)
	branches := dagAfterFork["branches"].(map[string]any)
	if _, ok := branches["fix-o2"]; !ok {
		t.Fatalf("expected new branch 'fix-o2' in DAG after forkBranch")
	}

	// 验证非法入参返回 {"ok":false,"error":"..."} 而不是崩溃
	badResp := b.LoadCapsule("!!!not-base64!!!")
	var badEnv map[string]any
	if err := json.Unmarshal([]byte(badResp), &badEnv); err != nil || badEnv["ok"].(bool) {
		t.Fatalf("expected graceful ok=false error envelope, got: %s", badResp)
	}
}

func TestRealFixturesEndToEndThroughWASMBridge(t *testing.T) {
	b := NewBridge()

	for _, spec := range fixtures.AllSpecs() {
		capObj, err := spec.Build()
		if err != nil {
			t.Fatalf("build fixture %s failed: %v", spec.Filename, err)
		}
		raw, err := atrace.Encode(capObj)
		if err != nil {
			t.Fatalf("encode fixture %s failed: %v", spec.Filename, err)
		}

		// 1. loadCapsule
		envLoad := decodeEnvelope(t, b.LoadCapsule(base64.StdEncoding.EncodeToString(raw)))
		ov := envLoad["data"].(map[string]any)
		capID := ov["id"].(string)
		defBranch := ov["defaultBranch"].(string)

		// 2. getDAG
		envDAG := decodeEnvelope(t, b.GetDAG(capID))
		dagData := envDAG["data"].(map[string]any)
		fsTrees := dagData["fsTrees"].(map[string]any)
		if len(fsTrees) == 0 {
			t.Fatalf("[%s] expected non-empty fsTrees in getDAG", spec.Filename)
		}

		// 3. analyzeKVCache & compileContext (O0..O3)
		for _, backend := range []string{"anthropic", "openai", "gemini", "deepseek", "vllm"} {
			envKV := decodeEnvelope(t, b.AnalyzeKVCache(capID, defBranch, backend))
			kvData := envKV["data"].(map[string]any)
			if backend == "anthropic" || backend == "deepseek" {
				t.Logf("[%s][%s] KV: steps=%v tokens=%v hitRate=%.3f wasted=$%.5f busts=%d causes=%v",
					spec.Filename, backend, kvData["totalSteps"], kvData["totalInputTokens"],
					kvData["hitRate"], kvData["wastedUSD"], len(kvData["bustEvents"].([]any)), kvData["bustCountByCause"])
			}

			for _, opt := range []string{"O0", "O1", "O2", "O3"} {
				envCC := decodeEnvelope(t, b.CompileContext(capID, defBranch, opt, backend))
				cc := envCC["data"].(map[string]any)
				if backend == "anthropic" || backend == "deepseek" {
					t.Logf("[%s][%s][%s] CC: tokens %v->%v (-%.1f%%) hitRate %.3f->%.3f cost $%.5f->$%.5f (-%.1f%%) ttft=%.2fx diffs=%d irNodes=%d pages=%d",
						spec.Filename, backend, opt,
						cc["beforeTokens"], cc["afterTokens"], cc["reductionPct"],
						cc["beforeCacheHitRate"], cc["afterCacheHitRate"],
						cc["beforeCostUSD"], cc["afterCostUSD"], cc["savingsPct"],
						cc["ttftSpeedup"], len(cc["diffs"].([]any)), len(cc["irNodes"].([]any)), len(cc["pageDirectory"].([]any)))
				}
			}
		}

		// 4. runCausalBisect
		envBi := decodeEnvelope(t, b.RunCausalBisect(capID, defBranch))
		bi := envBi["data"].(map[string]any)
		t.Logf("[%s] Bisect: culprit=%v (step %v) probes=%d poisons=%v",
			spec.Filename, bi["culpritNodeID"], bi["culpritStep"],
			len(bi["searchSteps"].([]any)), bi["minimalPoisonBlocks"])
	}
}
