package fixtures

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/chronodag/chronodag/internal/atrace"
	"github.com/chronodag/chronodag/internal/bisect"
	"github.com/chronodag/chronodag/internal/cas"
	"github.com/chronodag/chronodag/internal/compiler"
	"github.com/chronodag/chronodag/internal/dag"
	"github.com/chronodag/chronodag/internal/kvcache"
	"github.com/chronodag/chronodag/internal/merkle"
	"github.com/chronodag/chronodag/pkg/schema"
)

func TestBuildAndVerifyAllThreeFixturesEndToEnd(t *testing.T) {
	tmpDir := t.TempDir()
	written, err := GenerateAll(tmpDir)
	if err != nil {
		t.Fatalf("GenerateAll failed: %v", err)
	}
	if len(written) != 3 {
		t.Fatalf("expected 3 generated capsules, got %d", len(written))
	}

	// 1. 验证 auth-jwt-regression.atrace: 32 步主分支 + 2 条通过平行宇宙 + 第 19 步陈旧配置精准二分定位
	jwtCap, err := atrace.LoadFile(filepath.Join(tmpDir, "auth-jwt-regression.atrace"))
	if err != nil {
		t.Fatalf("LoadFile auth-jwt-regression: %v", err)
	}
	jwtMain, err := dag.Timeline(jwtCap, "main")
	if err != nil || len(jwtMain) != 32 {
		t.Fatalf("expected auth-jwt-regression main timeline 32 steps, got %d (err=%v)", len(jwtMain), err)
	}
	if len(jwtCap.Branches) != 3 {
		t.Fatalf("expected 3 branches (main + 2 fixes), got %d", len(jwtCap.Branches))
	}
	jwtBisect, err := bisect.Run(jwtCap, "main", nil)
	if err != nil {
		t.Fatalf("bisect auth-jwt-regression: %v", err)
	}
	if jwtBisect.CulpritStep != 19 {
		t.Fatalf("expected auth-jwt-regression culprit step 19, got %d (%s)", jwtBisect.CulpritStep, jwtBisect.CulpritLabel)
	}
	jwtStore, err := cas.NewMemoryStoreFromBlobs(jwtCap.Blobs, false)
	if err != nil {
		t.Fatalf("jwtStore: %v", err)
	}
	jwtDiff, err := dag.ComputeBranchDiff(jwtCap, jwtStore, "main", "fix/enforce-30s-skew")
	if err != nil || len(jwtDiff.FSDiffs) == 0 {
		t.Fatalf("expected non-empty FS diff between main and fix/enforce-30s-skew, err=%v diffs=%d", err, len(jwtDiff.FSDiffs))
	}

	// 2. 验证 kv-cache-avalanche.atrace: 28 步主分支 + 真实 KV 击穿事件 + ContextCC O1 显著提升命中率
	kvCap, err := atrace.LoadFile(filepath.Join(tmpDir, "kv-cache-avalanche.atrace"))
	if err != nil {
		t.Fatalf("LoadFile kv-cache-avalanche: %v", err)
	}
	kvMain, err := dag.Timeline(kvCap, "main")
	if err != nil || len(kvMain) != 28 {
		t.Fatalf("expected kv-cache-avalanche main timeline 28 steps, got %d (err=%v)", len(kvMain), err)
	}
	kvXray, err := kvcache.AnalyzeBranch(kvCap, "main", schema.ProviderAnthropic)
	if err != nil {
		t.Fatalf("kvcache AnalyzeBranch: %v", err)
	}
	if len(kvXray.BustEvents) < 5 {
		t.Fatalf("expected significant KV bust events in kv-cache-avalanche, got %d", len(kvXray.BustEvents))
	}
	kvCompO1, err := compiler.CompileBranch(kvCap, "main", compiler.OptLevelO1, schema.ProviderAnthropic)
	if err != nil {
		t.Fatalf("compiler O1 kv-cache-avalanche: %v", err)
	}
	if kvCompO1.AfterCacheHitRate <= kvCompO1.BeforeCacheHitRate {
		t.Fatalf("expected O1 to boost KV hit rate: before=%.3f after=%.3f", kvCompO1.BeforeCacheHitRate, kvCompO1.AfterCacheHitRate)
	}

	// 3. 验证 infinite-test-loop.atrace: 24 步主分支 + O2 DeadReadElimination/FailedLoopFolding 显著削减 Token
	loopCap, err := atrace.LoadFile(filepath.Join(tmpDir, "infinite-test-loop.atrace"))
	if err != nil {
		t.Fatalf("LoadFile infinite-test-loop: %v", err)
	}
	loopMain, err := dag.Timeline(loopCap, "main")
	if err != nil || len(loopMain) != 24 {
		t.Fatalf("expected infinite-test-loop main timeline 24 steps, got %d (err=%v)", len(loopMain), err)
	}
	loopCompO2, err := compiler.CompileBranch(loopCap, "main", compiler.OptLevelO2, schema.ProviderAnthropic)
	if err != nil {
		t.Fatalf("compiler O2 infinite-test-loop: %v", err)
	}
	if loopCompO2.SavedTokens <= 0 || loopCompO2.ReductionPct <= 0 {
		t.Fatalf("expected O2 to significantly reduce tokens in infinite-test-loop, got saved=%d pct=%.2f", loopCompO2.SavedTokens, loopCompO2.ReductionPct)
	}
	loopStore, err := cas.NewMemoryStoreFromBlobs(loopCap.Blobs, false)
	if err != nil {
		t.Fatalf("loopStore: %v", err)
	}
	filesHead, err := merkle.FlattenFiles(loopStore, loopMain[len(loopMain)-1].FSTreeHash)
	if err != nil || len(filesHead) < 3 {
		t.Fatalf("expected valid Merkle tree files in infinite-test-loop, got %d err=%v", len(filesHead), err)
	}

	t.Logf("[auth-jwt-regression] steps=%d branches=%d culpritStep=%d fsDiffs=%d",
		len(jwtMain), len(jwtCap.Branches), jwtBisect.CulpritStep, len(jwtDiff.FSDiffs))
	t.Logf("[kv-cache-avalanche] steps=%d busts=%d hitRate(O0->O1)=%.1f%%->%.1f%% savings=%.1f%%",
		len(kvMain), len(kvXray.BustEvents), kvCompO1.BeforeCacheHitRate*100, kvCompO1.AfterCacheHitRate*100, kvCompO1.SavingsPct)
	t.Logf("[infinite-test-loop] steps=%d savedTokens=%d reduction=%.1f%% cost(O0->O2)=$%.4f->$%.4f",
		len(loopMain), loopCompO2.SavedTokens, loopCompO2.ReductionPct, loopCompO2.BeforeCostUSD, loopCompO2.AfterCostUSD)
}

// TestEmitOfficialCapsules 当环境变量 CHRONODAG_EMIT_FIXTURES=1 时写出 3 个官方 .atrace 胶囊至
// core/examples/fixtures/ 与 web/public/capsules/。
func TestEmitOfficialCapsules(t *testing.T) {
	if os.Getenv("CHRONODAG_EMIT_FIXTURES") != "1" {
		t.Skip("set CHRONODAG_EMIT_FIXTURES=1 to emit official .atrace capsules")
	}
	paths, err := GenerateAll(
		".",
		filepath.Join("..", "..", "..", "web", "public", "capsules"),
	)
	if err != nil {
		t.Fatalf("emit official capsules failed: %v", err)
	}
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil || info.Size() == 0 {
			t.Fatalf("emitted capsule invalid: %s err=%v", p, err)
		}
		t.Logf("emitted %s (%d bytes)", p, info.Size())
	}
}
