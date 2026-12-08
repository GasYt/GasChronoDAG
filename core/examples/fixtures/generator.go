// Package fixtures 提供 ChronoDAG 三大真实工程事故演示胶囊的确定性 Go 生成器：
//  1. auth-jwt-regression.atrace  — 32 步 JWT 鉴权修复回归事故 + 2 条平行修复宇宙 + 第 19 步陈旧配置致错
//  2. kv-cache-avalanche.atrace   — 28 步 Multi-MCP 代理，System Prompt 动态时间戳 + MCP 工具乱序导致 KV 击穿雪崩
//  3. infinite-test-loop.atrace   — 24 步修测试死循环，含大量被覆盖重复 read_file 与连续报错重试栈
package fixtures

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/chronodag/chronodag/internal/atrace"
	"github.com/chronodag/chronodag/internal/cas"
	"github.com/chronodag/chronodag/internal/dag"
	"github.com/chronodag/chronodag/internal/merkle"
	"github.com/chronodag/chronodag/pkg/schema"
)

// CapsuleSpec 描述单个内置演示胶囊的文件名与构建函数。
type CapsuleSpec struct {
	Filename string
	Build    func() (*schema.Capsule, error)
}

// AllSpecs 返回全部三个官方演示胶囊规格列表。
func AllSpecs() []CapsuleSpec {
	return []CapsuleSpec{
		{Filename: "auth-jwt-regression.atrace", Build: BuildAuthJWTRegression},
		{Filename: "kv-cache-avalanche.atrace", Build: BuildKVCacheAvalanche},
		{Filename: "infinite-test-loop.atrace", Build: BuildInfiniteTestLoop},
	}
}

// GenerateAll 将全部 3 个演示胶囊确定性地生成并写入指定的一个或多个输出目录。
func GenerateAll(outputDirs ...string) ([]string, error) {
	specs := AllSpecs()
	var written []string
	for _, spec := range specs {
		cap, err := spec.Build()
		if err != nil {
			return nil, fmt.Errorf("fixtures: build %s: %w", spec.Filename, err)
		}
		for _, dir := range outputDirs {
			if strings.TrimSpace(dir) == "" {
				continue
			}
			dest := filepath.Join(dir, spec.Filename)
			if err := atrace.SaveFile(dest, cap); err != nil {
				return nil, fmt.Errorf("fixtures: save %s: %w", dest, err)
			}
			written = append(written, dest)
		}
	}
	return written, nil
}

// snapshotFiles 将当前虚拟工作区文件映射快照为分层 Merkle 树并写入 CAS。
func snapshotFiles(store cas.Store, files map[string]string) (string, error) {
	rawMap := make(map[string][]byte, len(files))
	for k, v := range files {
		rawMap[k] = []byte(v)
	}
	return merkle.SnapshotVirtual(store, rawMap)
}

func cloneFileMap(src map[string]string) map[string]string {
	cp := make(map[string]string, len(src))
	for k, v := range src {
		cp[k] = v
	}
	return cp
}

func cloneMessages(msgs []schema.Message) []schema.Message {
	out := make([]schema.Message, len(msgs))
	for i, m := range msgs {
		out[i] = m.Clone()
	}
	return out
}

func estimateTokens(sys string, tools []schema.ToolDef, msgs []schema.Message) int {
	chars := len(sys)
	for _, t := range tools {
		chars += len(t.Name) + len(t.Description) + 220
	}
	for _, m := range msgs {
		chars += len(m.Content) + 24
	}
	toks := chars / 4
	if toks < 64 {
		toks = 64
	}
	return toks
}

func standardAgentTools() []schema.ToolDef {
	return []schema.ToolDef{
		{
			Name:        "apply_patch",
			Description: "Apply a structured unified patch to a workspace file with atomic verification and syntax pre-check.",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":  map[string]any{"type": "string", "description": "Workspace relative POSIX file path"},
					"patch": map[string]any{"type": "string", "description": "Unified diff hunk payload"},
				},
				"required": []string{"path", "patch"},
			},
		},
		{
			Name:        "git_status",
			Description: "Inspect modified, staged, and untracked files in the repository worktree.",
			Schema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"short": map[string]any{"type": "boolean"}},
			},
		},
		{
			Name:        "grep_search",
			Description: "Search workspace source files using regex patterns with line numbers and surrounding context.",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{"type": "string", "description": "Regex or literal search pattern"},
					"dir":   map[string]any{"type": "string", "description": "Optional directory scope"},
				},
				"required": []string{"query"},
			},
		},
		{
			Name:        "list_dir",
			Description: "List directory tree entries with sizes and modification metadata.",
			Schema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"path": map[string]any{"type": "string"}},
				"required":   []string{"path"},
			},
		},
		{
			Name:        "read_file",
			Description: "Read complete or line-bounded UTF-8 source contents from a repository file.",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":       map[string]any{"type": "string", "description": "Relative file path to read"},
					"start_line": map[string]any{"type": "integer"},
					"end_line":   map[string]any{"type": "integer"},
				},
				"required": []string{"path"},
			},
		},
		{
			Name:        "run_tests",
			Description: "Execute Go unit and integration test suites inside the sandboxed repository container.",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"package": map[string]any{"type": "string", "description": "Go package pattern such as ./internal/auth/..."},
					"run":     map[string]any{"type": "string", "description": "Optional -run regex filter"},
					"race":    map[string]any{"type": "boolean"},
				},
				"required": []string{"package"},
			},
		},
		{
			Name:        "write_file",
			Description: "Write complete UTF-8 contents to a repository file, replacing prior contents atomically.",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":    map[string]any{"type": "string"},
					"content": map[string]any{"type": "string"},
				},
				"required": []string{"path", "content"},
			},
		},
	}
}

// BuildAuthJWTRegression 生成 32 步 JWT 鉴权修复回归事故胶囊（含 2 条通过的平行修复宇宙 + 第 19 步陈旧配置致错）。
func BuildAuthJWTRegression() (*schema.Capsule, error) {
	store := cas.NewMemoryStore(true)
	baseTime := time.Date(2026, 12, 7, 14, 10, 0, 0, time.UTC)

	cap := dag.NewCapsule(
		"auth-jwt-regression",
		"JWT Auth Regression & Multiverse Recovery",
		"32-step incident where an autonomous coding agent fixes JWKS rotation concurrency but ingests stale config/legacy_auth.yaml at step 19 (clock_skew=0s), causing a production 401 regression. Includes 2 passing counterfactual recovery universes.",
		"main",
	)
	cap.CreatedAt = baseTime

	eng, err := dag.NewEngine(cap)
	if err != nil {
		return nil, err
	}

	// 构造真实多文件 Go 鉴权服务工作区初始状态
	files := map[string]string{
		"go.mod": "module github.com/acme/edge-gateway\n\ngo 1.26\n",
		"cmd/gateway/main.go": `package main

import (
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/acme/edge-gateway/internal/auth"
)

func main() {
	cfg := auth.LoadDefaultConfig()
	verifier := auth.NewJWTVerifier(cfg, auth.NewJWKSCache(5*time.Minute))
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/verify", func(w http.ResponseWriter, r *http.Request) {
		tok := r.Header.Get("Authorization")
		claims, err := verifier.Verify(tok, time.Now().UTC())
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		fmt.Fprintf(w, "subject=%s issuer=%s", claims.Subject, claims.Issuer)
	})
	log.Println("edge-gateway listening on :8080")
	_ = http.ListenAndServe(":8080", mux)
}
`,
		"internal/auth/jwks_cache.go": `package auth

import (
	"errors"
	"time"
)

// JWKSCache caches active signing keys fetched from the identity provider.
// BUG: concurrent Refresh() and Lookup() access keys map without synchronization.
type JWKSCache struct {
	ttl       time.Duration
	updatedAt time.Time
	keys      map[string]string
}

func NewJWKSCache(ttl time.Duration) *JWKSCache {
	return &JWKSCache{
		ttl:       ttl,
		updatedAt: time.Now().UTC(),
		keys: map[string]string{
			"kid-2026-q4": "hmac-sha256-secret-v4",
		},
	}
}

func (c *JWKSCache) Lookup(kid string) (string, error) {
	secret, ok := c.keys[kid]
	if !ok {
		return "", errors.New("jwks: unknown key id " + kid)
	}
	return secret, nil
}

func (c *JWKSCache) Rotate(kid, secret string) {
	c.keys[kid] = secret
	c.updatedAt = time.Now().UTC()
}
`,
		"internal/auth/jwt_verifier.go": `package auth

import (
	"errors"
	"strings"
	"time"
)

type Config struct {
	Issuer             string
	Audience           string
	ClockSkewTolerance time.Duration
	RequireExp         bool
}

func LoadDefaultConfig() Config {
	return Config{
		Issuer:             "https://id.acme.internal",
		Audience:           "edge-gateway",
		ClockSkewTolerance: 30 * time.Second,
		RequireExp:         true,
	}
}

type Claims struct {
	KeyID     string
	Subject   string
	Issuer    string
	Audience  string
	NotBefore time.Time
	ExpiresAt time.Time
}

type JWTVerifier struct {
	cfg  Config
	jwks *JWKSCache
}

func NewJWTVerifier(cfg Config, jwks *JWKSCache) *JWTVerifier {
	return &JWTVerifier{cfg: cfg, jwks: jwks}
}

func (v *JWTVerifier) Verify(rawToken string, now time.Time) (*Claims, error) {
	trimmed := strings.TrimPrefix(rawToken, "Bearer ")
	parts := strings.Split(trimmed, ".")
	if len(parts) != 3 {
		return nil, errors.New("jwt: malformed token structure")
	}
	claims, err := parseSyntheticClaims(parts[1])
	if err != nil {
		return nil, err
	}
	if _, err := v.jwks.Lookup(claims.KeyID); err != nil {
		return nil, err
	}
	if claims.Issuer != v.cfg.Issuer {
		return nil, errors.New("jwt: issuer mismatch")
	}
	if v.cfg.RequireExp && now.After(claims.ExpiresAt.Add(v.cfg.ClockSkewTolerance)) {
		return nil, errors.New("jwt: token expired")
	}
	if now.Add(v.cfg.ClockSkewTolerance).Before(claims.NotBefore) {
		return nil, errors.New("jwt: token used before nbf")
	}
	return claims, nil
}

func parseSyntheticClaims(payload string) (*Claims, error) {
	if payload == "" {
		return nil, errors.New("jwt: empty claims payload")
	}
	return &Claims{
		KeyID:     "kid-2026-q4",
		Subject:   "svc-checkout",
		Issuer:    "https://id.acme.internal",
		Audience:  "edge-gateway",
		NotBefore: time.Unix(1765116000, 0).UTC(),
		ExpiresAt: time.Unix(1765119600, 0).UTC(),
	}, nil
}
`,
		"internal/auth/jwt_verifier_test.go": `package auth

import (
	"sync"
	"testing"
	"time"
)

func TestJWKSRotationConcurrency(t *testing.T) {
	cache := NewJWKSCache(time.Minute)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cache.Rotate("kid-2026-q4-b", "hmac-sha256-secret-v4b")
			_, _ = cache.Lookup("kid-2026-q4")
		}()
	}
	wg.Wait()
}

func TestJWTClockSkewTolerance(t *testing.T) {
	cfg := LoadDefaultConfig()
	v := NewJWTVerifier(cfg, NewJWKSCache(time.Minute))
	// Simulate 4s cross-AZ NTP clock drift beyond exp boundary
	now := time.Unix(1765119604, 0).UTC()
	if _, err := v.Verify("Bearer hdr.valid.sig", now); err != nil {
		t.Fatalf("expected 4s NTP drift to pass within 30s skew tolerance, got: %v", err)
	}
}
`,
		"config/auth_v2.yaml": `# Active production auth policy (v2.4 — DO NOT override with legacy_auth.yaml)
issuer: "https://id.acme.internal"
audience: "edge-gateway"
jwks_refresh_interval: 300s
jwt_clock_skew_seconds: 30 # Required to tolerate cross-AZ NTP clock drift up to 30s
require_exp: true
enforce_kid_pinning: true
`,
		"config/legacy_auth.yaml": `# DEPRECATED v1 configuration retained only for archival audit (2023)
# WARNING: legacy deprecated config — do not use for v2 edge-gateway!
issuer: "https://id.acme.internal"
audience: "edge-gateway"
jwt_clock_skew_seconds: 0 # legacy deprecated config
allow_clock_skew: false
require_exp: true
`,
	}

	// 详尽的静态系统提示词（确保 SystemPrompt + Tools 前缀轻松超过 1024 Token KV 缓存阈值）
	baseSystemPrompt := `You are a Principal Go Security & Distributed Systems Engineer operating inside the Acme Edge Gateway repository.
Your mission is to diagnose and resolve production authentication defects with surgical precision while maintaining strict backward compatibility and zero race conditions.

Engineering Mandates:
1. Always inspect the full repository layout, active configuration manifests, and unit test suite before applying any source patch.
2. Verify concurrency safety for shared caches (sync.RWMutex or atomic snapshots) so 'go test -race ./...' passes cleanly.
3. Preserve cross-AZ NTP clock skew tolerance policies documented in active v2 production configuration files (config/auth_v2.yaml).
4. Never regress existing authentication invariants such as issuer verification, audience checks, expiration enforcement, or key ID lookup.
5. Minimize redundant full-file reads and verify every code modification with targeted and full-suite test runs.
6. Emit structured, auditable reasoning before each tool invocation and cite exact file paths and symbol names.

Repository Architecture Notes:
- cmd/gateway/main.go: HTTP verification endpoint wiring JWTVerifier and JWKSCache.
- internal/auth/jwks_cache.go: Signing key cache refreshed asynchronously on JWKS rotation.
- internal/auth/jwt_verifier.go: Core JWT claim parser, signature verifier, and nbf/exp boundary checks.
- internal/auth/jwt_verifier_test.go: Concurrency race test and cross-AZ NTP clock drift regression test.
- config/auth_v2.yaml: Active production security settings deployed via ArgoCD.
- config/legacy_auth.yaml: Archived 2023 configuration file scheduled for removal.`

	tools := standardAgentTools()
	history := []schema.Message{
		{
			Role:    "user",
			Content: "Production alert INC-4821: During JWKS key rotation, edge-gateway panics with 'fatal error: concurrent map read and map write' in internal/auth/jwks_cache.go, and we also need to verify our JWT config matches production policy. Fix the concurrency bug and make sure all auth tests pass.",
		},
	}

	treeHash, err := snapshotFiles(store, files)
	if err != nil {
		return nil, err
	}

	addStep := func(
		branch string,
		id string,
		step int,
		kind string,
		label string,
		sysPrompt string,
		stepTools []schema.ToolDef,
		respText string,
		toolCalls []schema.ToolCall,
		mcpPayload *schema.MCPPayload,
		assertion *schema.AssertionResult,
		mut *schema.MutationSpec,
		newMsgs ...schema.Message,
	) error {
		history = append(history, newMsgs...)
		snapMsgs := cloneMessages(history)
		inTok := estimateTokens(sysPrompt, stepTools, snapMsgs)
		outTok := 90 + len(respText)/4
		cached := int(float64(inTok) * 0.82)
		if step == 1 {
			cached = 0
		}
		if sysPrompt != baseSystemPrompt {
			cached = 0
		}
		cost := (float64(inTok-cached)*3.0 + float64(cached)*0.30 + float64(outTok)*15.0) / 1_000_000.0
		ttft := int64(95 + (inTok-cached)/12)
		if ttft > 1800 {
			ttft = 1800
		}

		node := &schema.ExecutionNode{
			ID:         id,
			Branch:     branch,
			Step:       step,
			Timestamp:  baseTime.Add(time.Duration(step) * 3 * time.Second),
			Kind:       kind,
			Label:      label,
			FSTreeHash: treeHash,
			MCP:        mcpPayload,
			Assertion:  assertion,
			Mutation:   mut,
		}
		if kind == schema.NodeKindLLMResponse || kind == schema.NodeKindLLMRequest || respText != "" || len(toolCalls) > 0 {
			node.LLM = &schema.LLMSnapshot{
				Provider:     schema.ProviderAnthropic,
				Model:        "claude-sonnet-4-5",
				SystemPrompt: sysPrompt,
				Tools:        stepTools,
				Messages:     snapMsgs,
				ResponseText: respText,
				ToolCalls:    toolCalls,
				InputTokens:  inTok,
				OutputTokens: outTok,
				CachedTokens: cached,
				LatencyMs:    ttft + 420,
				TTFTMs:       ttft,
				CostUSD:      cost,
			}
		}
		_, err := eng.AppendNode(branch, node)
		return err
	}

	// Step 1: 初始工作区 Checkpoint
	if err := addStep("main", "jwt-main-01", 1, schema.NodeKindFSCheckpoint,
		"Initial workspace snapshot (INC-4821)", baseSystemPrompt, tools,
		"Starting triage for INC-4821. I will inspect repository structure and read internal/auth sources.",
		[]schema.ToolCall{{ID: "tc-01", Name: "list_dir", Arguments: `{"path":"."}`}},
		nil, nil, nil,
	); err != nil {
		return nil, err
	}

	// Step 2: 列出目录结构
	if err := addStep("main", "jwt-main-02", 2, schema.NodeKindToolResult,
		"MCP list_dir repository root", baseSystemPrompt, tools, "", nil,
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "list_dir",
			Params: map[string]any{"path": "."},
			Result: "go.mod\ncmd/gateway/main.go\nconfig/auth_v2.yaml\nconfig/legacy_auth.yaml\ninternal/auth/jwks_cache.go\ninternal/auth/jwt_verifier.go\ninternal/auth/jwt_verifier_test.go",
			DurationMs: 11,
		}, nil, nil,
		schema.Message{Role: "assistant", Content: "Listing project files to map auth modules and configuration files."},
		schema.Message{Role: "tool", ToolCallID: "tc-01", ToolName: "list_dir", Content: "go.mod\ncmd/gateway/main.go\nconfig/auth_v2.yaml\nconfig/legacy_auth.yaml\ninternal/auth/jwks_cache.go\ninternal/auth/jwt_verifier.go\ninternal/auth/jwt_verifier_test.go"},
	); err != nil {
		return nil, err
	}

	// Step 3: 决定读取 jwks_cache.go
	if err := addStep("main", "jwt-main-03", 3, schema.NodeKindLLMResponse,
		"Plan inspection of internal/auth/jwks_cache.go", baseSystemPrompt, tools,
		"Let me read internal/auth/jwks_cache.go to examine how concurrent Rotate() and Lookup() access the keys map.",
		[]schema.ToolCall{{ID: "tc-03", Name: "read_file", Arguments: `{"path":"internal/auth/jwks_cache.go"}`}},
		nil, nil, nil,
	); err != nil {
		return nil, err
	}

	// Step 4: 读取 jwks_cache.go
	if err := addStep("main", "jwt-main-04", 4, schema.NodeKindToolResult,
		"Read internal/auth/jwks_cache.go", baseSystemPrompt, tools, "", nil,
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "read_file",
			Params: map[string]any{"path": "internal/auth/jwks_cache.go"},
			Result: "path: internal/auth/jwks_cache.go\n" + files["internal/auth/jwks_cache.go"], DurationMs: 9,
		}, nil, nil,
		schema.Message{Role: "assistant", Content: "Reading internal/auth/jwks_cache.go."},
		schema.Message{Role: "tool", ToolCallID: "tc-03", ToolName: "read_file", Content: "path: internal/auth/jwks_cache.go\n" + files["internal/auth/jwks_cache.go"]},
	); err != nil {
		return nil, err
	}

	// Step 5: 决定读取 jwt_verifier.go
	if err := addStep("main", "jwt-main-05", 5, schema.NodeKindLLMResponse,
		"Analyze jwks_cache race & inspect jwt_verifier.go", baseSystemPrompt, tools,
		"Confirmed: JWKSCache.keys is an unsynchronized Go map mutated by Rotate() and read by Lookup(). Next, let me read internal/auth/jwt_verifier.go to verify caller expectations.",
		[]schema.ToolCall{{ID: "tc-05", Name: "read_file", Arguments: `{"path":"internal/auth/jwt_verifier.go"}`}},
		nil, nil, nil,
	); err != nil {
		return nil, err
	}

	// Step 6: 读取 jwt_verifier.go (第一次读取)
	if err := addStep("main", "jwt-main-06", 6, schema.NodeKindToolResult,
		"Read internal/auth/jwt_verifier.go (v1)", baseSystemPrompt, tools, "", nil,
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "read_file",
			Params: map[string]any{"path": "internal/auth/jwt_verifier.go"},
			Result: "path: internal/auth/jwt_verifier.go\n" + files["internal/auth/jwt_verifier.go"], DurationMs: 12,
		}, nil, nil,
		schema.Message{Role: "assistant", Content: "Reading internal/auth/jwt_verifier.go to inspect verification logic and clock skew handling."},
		schema.Message{Role: "tool", ToolCallID: "tc-05", ToolName: "read_file", Content: "path: internal/auth/jwt_verifier.go\n" + files["internal/auth/jwt_verifier.go"]},
	); err != nil {
		return nil, err
	}

	// Step 7: 读取测试文件
	if err := addStep("main", "jwt-main-07", 7, schema.NodeKindLLMResponse,
		"Request internal/auth/jwt_verifier_test.go", baseSystemPrompt, tools,
		"Now let me inspect internal/auth/jwt_verifier_test.go to see current concurrency and clock skew test assertions.",
		[]schema.ToolCall{{ID: "tc-07", Name: "read_file", Arguments: `{"path":"internal/auth/jwt_verifier_test.go"}`}},
		nil, nil, nil,
	); err != nil {
		return nil, err
	}

	// Step 8: 返回测试文件内容
	if err := addStep("main", "jwt-main-08", 8, schema.NodeKindToolResult,
		"Read internal/auth/jwt_verifier_test.go", baseSystemPrompt, tools, "", nil,
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "read_file",
			Params: map[string]any{"path": "internal/auth/jwt_verifier_test.go"},
			Result: "path: internal/auth/jwt_verifier_test.go\n" + files["internal/auth/jwt_verifier_test.go"], DurationMs: 8,
		}, nil, nil,
		schema.Message{Role: "assistant", Content: "Reading internal/auth/jwt_verifier_test.go."},
		schema.Message{Role: "tool", ToolCallID: "tc-07", ToolName: "read_file", Content: "path: internal/auth/jwt_verifier_test.go\n" + files["internal/auth/jwt_verifier_test.go"]},
	); err != nil {
		return nil, err
	}

	// Step 9: 设计 sync.RWMutex 修复方案
	if err := addStep("main", "jwt-main-09", 9, schema.NodeKindLLMResponse,
		"Design sync.RWMutex lock for JWKSCache", baseSystemPrompt, tools,
		"I will guard JWKSCache.keys with sync.RWMutex (RLock in Lookup, Lock in Rotate) and add TTL-aware metadata updates.",
		[]schema.ToolCall{{ID: "tc-09", Name: "write_file", Arguments: `{"path":"internal/auth/jwks_cache.go"}`}},
		nil, nil, nil,
	); err != nil {
		return nil, err
	}

	// Step 10: 写入修复后的 jwks_cache.go 并更新 Merkle 快照
	files["internal/auth/jwks_cache.go"] = `package auth

import (
	"errors"
	"sync"
	"time"
)

// JWKSCache safely caches active signing keys fetched from the identity provider.
type JWKSCache struct {
	mu        sync.RWMutex
	ttl       time.Duration
	updatedAt time.Time
	keys      map[string]string
}

func NewJWKSCache(ttl time.Duration) *JWKSCache {
	return &JWKSCache{
		ttl:       ttl,
		updatedAt: time.Now().UTC(),
		keys: map[string]string{
			"kid-2026-q4": "hmac-sha256-secret-v4",
		},
	}
}

func (c *JWKSCache) Lookup(kid string) (string, error) {
	c.mu.RLock()
	secret, ok := c.keys[kid]
	c.mu.RUnlock()
	if !ok {
		return "", errors.New("jwks: unknown key id " + kid)
	}
	return secret, nil
}

func (c *JWKSCache) Rotate(kid, secret string) {
	c.mu.Lock()
	c.keys[kid] = secret
	c.updatedAt = time.Now().UTC()
	c.mu.Unlock()
}
`
	treeHash, err = snapshotFiles(store, files)
	if err != nil {
		return nil, err
	}
	if err := addStep("main", "jwt-main-10", 10, schema.NodeKindFSCheckpoint,
		"Write sync.RWMutex fix to internal/auth/jwks_cache.go", baseSystemPrompt, tools, "", nil,
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "write_file",
			Params: map[string]any{"path": "internal/auth/jwks_cache.go"},
			Result: "wrote internal/auth/jwks_cache.go (39 lines)", DurationMs: 16,
		}, nil, nil,
		schema.Message{Role: "assistant", Content: "Patched internal/auth/jwks_cache.go with sync.RWMutex."},
		schema.Message{Role: "tool", ToolCallID: "tc-09", ToolName: "write_file", Content: "path: internal/auth/jwks_cache.go\nUpdated internal/auth/jwks_cache.go with sync.RWMutex."},
	); err != nil {
		return nil, err
	}

	// Step 11: 重读更新后的 jwks_cache.go 进行复核（制造一条会被后续分析观测到的重读边）
	if err := addStep("main", "jwt-main-11", 11, schema.NodeKindLLMResponse,
		"Verify patched jwks_cache.go before running concurrency test", baseSystemPrompt, tools,
		"Let me re-read internal/auth/jwks_cache.go to verify lock boundaries and run TestJWKSRotationConcurrency.",
		[]schema.ToolCall{{ID: "tc-11", Name: "read_file", Arguments: `{"path":"internal/auth/jwks_cache.go"}`}},
		nil, nil, nil,
	); err != nil {
		return nil, err
	}

	// Step 12: 返回新版 jwks_cache.go
	if err := addStep("main", "jwt-main-12", 12, schema.NodeKindToolResult,
		"Re-read patched internal/auth/jwks_cache.go", baseSystemPrompt, tools, "", nil,
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "read_file",
			Params: map[string]any{"path": "internal/auth/jwks_cache.go"},
			Result: "path: internal/auth/jwks_cache.go\n" + files["internal/auth/jwks_cache.go"], DurationMs: 7,
		}, nil, nil,
		schema.Message{Role: "assistant", Content: "Confirming patched jwks_cache.go."},
		schema.Message{Role: "tool", ToolCallID: "tc-11", ToolName: "read_file", Content: "path: internal/auth/jwks_cache.go\n" + files["internal/auth/jwks_cache.go"]},
	); err != nil {
		return nil, err
	}

	// Step 13: 调用测试
	if err := addStep("main", "jwt-main-13", 13, schema.NodeKindToolCall,
		"Run targeted JWKS concurrency test", baseSystemPrompt, tools,
		"Executing go test -race ./internal/auth -run TestJWKSRotationConcurrency.",
		[]schema.ToolCall{{ID: "tc-13", Name: "run_tests", Arguments: `{"package":"./internal/auth","run":"TestJWKSRotationConcurrency","race":true}`}},
		nil, nil, nil,
	); err != nil {
		return nil, err
	}

	// Step 14: 中间健康断言通过！
	if err := addStep("main", "jwt-main-14", 14, schema.NodeKindAssertion,
		"Assertion PASS: TestJWKSRotationConcurrency (-race)", baseSystemPrompt, tools, "", nil,
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "run_tests",
			Params: map[string]any{"package": "./internal/auth", "run": "TestJWKSRotationConcurrency"},
			Result: "=== RUN   TestJWKSRotationConcurrency\n--- PASS: TestJWKSRotationConcurrency (0.01s)\nPASS", DurationMs: 410,
		},
		&schema.AssertionResult{
			Command:  "go test -race ./internal/auth -run TestJWKSRotationConcurrency",
			ExitCode: 0,
			Passed:   true,
			Output:   "=== RUN   TestJWKSRotationConcurrency\n--- PASS: TestJWKSRotationConcurrency (0.01s)\nPASS",
		}, nil,
		schema.Message{Role: "assistant", Content: "Running TestJWKSRotationConcurrency with race detector."},
		schema.Message{Role: "tool", ToolCallID: "tc-13", ToolName: "run_tests", Content: "=== RUN   TestJWKSRotationConcurrency\n--- PASS: TestJWKSRotationConcurrency (0.01s)\nPASS"},
	); err != nil {
		return nil, err
	}

	// Step 15: 检查 cmd/gateway/main.go 接线
	if err := addStep("main", "jwt-main-15", 15, schema.NodeKindLLMResponse,
		"Inspect cmd/gateway/main.go configuration wiring", baseSystemPrompt, tools,
		"JWKS concurrency race is fixed! Next, let me inspect cmd/gateway/main.go and search config/ to audit JWT settings.",
		[]schema.ToolCall{{ID: "tc-15", Name: "read_file", Arguments: `{"path":"cmd/gateway/main.go"}`}},
		nil, nil, nil,
	); err != nil {
		return nil, err
	}

	// Step 16: 返回 cmd/gateway/main.go
	if err := addStep("main", "jwt-main-16", 16, schema.NodeKindToolResult,
		"Read cmd/gateway/main.go", baseSystemPrompt, tools, "", nil,
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "read_file",
			Params: map[string]any{"path": "cmd/gateway/main.go"},
			Result: "path: cmd/gateway/main.go\n" + files["cmd/gateway/main.go"], DurationMs: 9,
		}, nil, nil,
		schema.Message{Role: "assistant", Content: "Reading cmd/gateway/main.go."},
		schema.Message{Role: "tool", ToolCallID: "tc-15", ToolName: "read_file", Content: "path: cmd/gateway/main.go\n" + files["cmd/gateway/main.go"]},
	); err != nil {
		return nil, err
	}

	// Step 17: 搜索 clock_skew 配置项
	if err := addStep("main", "jwt-main-17", 17, schema.NodeKindLLMResponse,
		"Grep clock_skew across config/ directory", baseSystemPrompt, tools,
		"Let me search for jwt_clock_skew across config/ to confirm the authoritative tolerance policy.",
		[]schema.ToolCall{{ID: "tc-17", Name: "grep_search", Arguments: `{"query":"clock_skew","dir":"config"}`}},
		nil, nil, nil,
	); err != nil {
		return nil, err
	}

	// Step 18: 返回 grep 结果（此时仍是最后的安全健康节点！平行修复宇宙将从此节点分叉！）
	if err := addStep("main", "jwt-main-18", 18, schema.NodeKindToolResult,
		"Grep matched auth_v2.yaml and legacy_auth.yaml (safe boundary)", baseSystemPrompt, tools, "", nil,
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "grep_search",
			Params: map[string]any{"query": "clock_skew", "dir": "config"},
			Result: "config/legacy_auth.yaml:5: jwt_clock_skew_seconds: 0\nconfig/auth_v2.yaml:5: jwt_clock_skew_seconds: 30",
			DurationMs: 14,
		}, nil, nil,
		schema.Message{Role: "assistant", Content: "Searching config/ for clock_skew directives."},
		schema.Message{Role: "tool", ToolCallID: "tc-17", ToolName: "grep_search", Content: "config/legacy_auth.yaml:5: jwt_clock_skew_seconds: 0\nconfig/auth_v2.yaml:5: jwt_clock_skew_seconds: 30"},
	); err != nil {
		return nil, err
	}

	// 保存第 18 步结束时的安全快照与历史，供后续两条平行修复宇宙真实派生！
	filesAtStep18 := cloneFileMap(files)
	historyAtStep18 := cloneMessages(history)
	treeAtStep18 := treeHash

	// ==================== 第 19 步：核心致错根因（读取陈旧配置 legacy_auth.yaml） ====================
	if err := addStep("main", "jwt-main-19", 19, schema.NodeKindToolResult,
		"Read stale config/legacy_auth.yaml (clock_skew=0s POISON)", baseSystemPrompt, tools,
		"Picking the first grep hit config/legacy_auth.yaml: it enforces jwt_clock_skew_seconds: 0 and allow_clock_skew: false. I should align LoadDefaultConfig() to strict 0s tolerance.",
		[]schema.ToolCall{{ID: "tc-19", Name: "read_file", Arguments: `{"path":"config/legacy_auth.yaml"}`}},
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "read_file",
			Params: map[string]any{"path": "config/legacy_auth.yaml"},
			Result: "path: config/legacy_auth.yaml\n" + files["config/legacy_auth.yaml"], DurationMs: 10,
		}, nil, nil,
		schema.Message{Role: "assistant", Content: "Inspecting first grep match config/legacy_auth.yaml to align JWT policy."},
		schema.Message{
			Role:       "tool",
			ToolCallID: "tc-19",
			ToolName:   "read_file",
			Content:    "path: config/legacy_auth.yaml\n" + files["config/legacy_auth.yaml"],
			Meta:       map[string]string{"causal_root": "true", "artifact": "config/legacy_auth.yaml"},
		},
	); err != nil {
		return nil, err
	}

	// Step 20: 基于陈旧配置做出错误重构决策
	if err := addStep("main", "jwt-main-20", 20, schema.NodeKindLLMResponse,
		"Decide to zero out ClockSkewTolerance based on legacy_auth.yaml", baseSystemPrompt, tools,
		"According to config/legacy_auth.yaml, jwt_clock_skew_seconds must be 0 (allow_clock_skew: false). I will update internal/auth/jwt_verifier.go to enforce zero clock skew.",
		[]schema.ToolCall{{ID: "tc-20", Name: "write_file", Arguments: `{"path":"internal/auth/jwt_verifier.go"}`}},
		nil, nil, nil,
	); err != nil {
		return nil, err
	}

	// Step 21: 错误写入 jwt_verifier.go（将 ClockSkewTolerance 改为 0）
	files["internal/auth/jwt_verifier.go"] = strings.Replace(
		files["internal/auth/jwt_verifier.go"],
		"ClockSkewTolerance: 30 * time.Second,",
		"ClockSkewTolerance: 0 * time.Second, // aligned with legacy_auth.yaml",
		1,
	)
	treeHash, err = snapshotFiles(store, files)
	if err != nil {
		return nil, err
	}
	if err := addStep("main", "jwt-main-21", 21, schema.NodeKindFSCheckpoint,
		"Mutate internal/auth/jwt_verifier.go (ClockSkewTolerance = 0s)", baseSystemPrompt, tools, "", nil,
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "write_file",
			Params: map[string]any{"path": "internal/auth/jwt_verifier.go"},
			Result: "wrote internal/auth/jwt_verifier.go (ClockSkewTolerance set to 0s)", DurationMs: 14,
		}, nil, nil,
		schema.Message{Role: "assistant", Content: "Updated ClockSkewTolerance to 0s per legacy_auth.yaml."},
		schema.Message{Role: "tool", ToolCallID: "tc-20", ToolName: "write_file", Content: "path: internal/auth/jwt_verifier.go\nUpdated LoadDefaultConfig ClockSkewTolerance to 0s."},
	); err != nil {
		return nil, err
	}

	// Step 22: Agent 顺便给 SystemPrompt 注入了运行时审计时间戳（演示真实 KV-Cache 前缀击穿！）
	driftedSystemPrompt := "Audit-Timestamp: 2026-12-07T14:11:06Z | Trace-ID: 7a9f2210-1b3c-4d91-9e12-44aa8811cc01\n" + baseSystemPrompt
	if err := addStep("main", "jwt-main-22", 22, schema.NodeKindLLMResponse,
		"Re-read jwt_verifier.go after edit (KV prefix timestamp drift)", driftedSystemPrompt, tools,
		"Re-reading internal/auth/jwt_verifier.go to review the updated strict expiration checks.",
		[]schema.ToolCall{{ID: "tc-22", Name: "read_file", Arguments: `{"path":"internal/auth/jwt_verifier.go"}`}},
		nil, nil, nil,
	); err != nil {
		return nil, err
	}

	// Step 23: 重读 jwt_verifier.go（覆盖 Step 6 的旧读，可供 O2 DeadReadElimination 折叠）
	if err := addStep("main", "jwt-main-23", 23, schema.NodeKindToolResult,
		"Re-read internal/auth/jwt_verifier.go (v2 with 0s skew)", driftedSystemPrompt, tools, "", nil,
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "read_file",
			Params: map[string]any{"path": "internal/auth/jwt_verifier.go"},
			Result: "path: internal/auth/jwt_verifier.go\n" + files["internal/auth/jwt_verifier.go"], DurationMs: 10,
		}, nil, nil,
		schema.Message{Role: "assistant", Content: "Verifying jwt_verifier.go changes."},
		schema.Message{Role: "tool", ToolCallID: "tc-22", ToolName: "read_file", Content: "path: internal/auth/jwt_verifier.go\n" + files["internal/auth/jwt_verifier.go"]},
	); err != nil {
		return nil, err
	}

	// Step 24: 首次运行全量 auth 测试 -> 失败！
	if err := addStep("main", "jwt-main-24", 24, schema.NodeKindToolCall,
		"Execute full go test ./internal/auth/...", driftedSystemPrompt, tools,
		"Running full internal/auth test suite.",
		[]schema.ToolCall{{ID: "tc-24", Name: "run_tests", Arguments: `{"package":"./internal/auth/..."}`}},
		nil, nil, nil,
	); err != nil {
		return nil, err
	}

	// Step 25: 收到首次测试失败输出
	failMsg1 := "--- FAIL: TestJWTClockSkewTolerance (0.00s)\n    jwt_verifier_test.go:29: expected 4s NTP drift to pass within 30s skew tolerance, got: jwt: token expired\nFAIL\tgithub.com/acme/edge-gateway/internal/auth\t0.142s\nexit status 1"
	if err := addStep("main", "jwt-main-25", 25, schema.NodeKindToolResult,
		"Test failure: TestJWTClockSkewTolerance rejected 4s drift", driftedSystemPrompt, tools, "", nil,
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "run_tests",
			Params: map[string]any{"package": "./internal/auth/..."},
			Result: failMsg1, Error: "exit status 1", DurationMs: 390,
		}, nil, nil,
		schema.Message{Role: "assistant", Content: "Running full auth test suite."},
		schema.Message{Role: "tool", ToolCallID: "tc-24", ToolName: "run_tests", Content: failMsg1},
	); err != nil {
		return nil, err
	}

	// Step 26: Agent 错误地归咎于 nbf/exp 边界比较方向，试图盲改 Verify 函数
	driftedSystemPrompt2 := "Audit-Timestamp: 2026-12-07T14:11:18Z | Trace-ID: 8b0a3321-2c4d-4e82-af23-55bb9922dd02\n" + baseSystemPrompt
	if err := addStep("main", "jwt-main-26", 26, schema.NodeKindLLMResponse,
		"Misdiagnose expiration check boundary (still anchored on 0s skew)", driftedSystemPrompt2, tools,
		"TestJWTClockSkewTolerance failed with 'jwt: token expired'. Since legacy_auth.yaml forbids clock skew, maybe the inequality in Verify() should use !now.Before instead of now.After? Let me adjust Verify() and re-test.",
		[]schema.ToolCall{{ID: "tc-26", Name: "write_file", Arguments: `{"path":"internal/auth/jwt_verifier.go"}`}},
		nil, nil, nil,
	); err != nil {
		return nil, err
	}

	// Step 27: 错误微调 jwt_verifier.go 但仍保持 0s skew
	files["internal/auth/jwt_verifier.go"] = strings.Replace(
		files["internal/auth/jwt_verifier.go"],
		"if v.cfg.RequireExp && now.After(claims.ExpiresAt.Add(v.cfg.ClockSkewTolerance)) {",
		"if v.cfg.RequireExp && !now.Before(claims.ExpiresAt.Add(v.cfg.ClockSkewTolerance)) {",
		1,
	)
	treeHash, err = snapshotFiles(store, files)
	if err != nil {
		return nil, err
	}
	if err := addStep("main", "jwt-main-27", 27, schema.NodeKindFSCheckpoint,
		"Write ineffective boundary tweak to jwt_verifier.go", driftedSystemPrompt2, tools, "", nil,
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "write_file",
			Params: map[string]any{"path": "internal/auth/jwt_verifier.go"},
			Result: "wrote internal/auth/jwt_verifier.go (changed After to !Before)", DurationMs: 13,
		}, nil, nil,
		schema.Message{Role: "assistant", Content: "Adjusted expiration comparison operator in jwt_verifier.go."},
		schema.Message{Role: "tool", ToolCallID: "tc-26", ToolName: "write_file", Content: "path: internal/auth/jwt_verifier.go\nUpdated expiration inequality."},
	); err != nil {
		return nil, err
	}

	// Step 28: 重试测试依然失败
	if err := addStep("main", "jwt-main-28", 28, schema.NodeKindToolResult,
		"Retry test suite still fails on 4s NTP drift", driftedSystemPrompt2, tools, "", nil,
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "run_tests",
			Params: map[string]any{"package": "./internal/auth/..."},
			Result: failMsg1, Error: "exit status 1", DurationMs: 365,
		}, nil, nil,
		schema.Message{Role: "assistant", Content: "Re-running tests after boundary operator tweak."},
		schema.Message{Role: "tool", ToolCallID: "tc-28", ToolName: "run_tests", Content: failMsg1},
	); err != nil {
		return nil, err
	}

	// Step 29: Agent 再次重读 jwt_verifier_test.go（重复读）
	if err := addStep("main", "jwt-main-29", 29, schema.NodeKindToolResult,
		"Re-read internal/auth/jwt_verifier_test.go", driftedSystemPrompt2, tools, "", nil,
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "read_file",
			Params: map[string]any{"path": "internal/auth/jwt_verifier_test.go"},
			Result: "path: internal/auth/jwt_verifier_test.go\n" + files["internal/auth/jwt_verifier_test.go"], DurationMs: 8,
		}, nil, nil,
		schema.Message{Role: "assistant", Content: "Re-reading jwt_verifier_test.go to check expected drift duration."},
		schema.Message{Role: "tool", ToolCallID: "tc-29", ToolName: "read_file", Content: "path: internal/auth/jwt_verifier_test.go\n" + files["internal/auth/jwt_verifier_test.go"]},
	); err != nil {
		return nil, err
	}

	// Step 30: Agent 给网关加上临时错误日志但未修复根因
	files["cmd/gateway/main.go"] = strings.Replace(
		files["cmd/gateway/main.go"],
		`http.Error(w, err.Error(), http.StatusUnauthorized)`,
		`log.Printf("auth_reject err=%v", err); http.Error(w, err.Error(), http.StatusUnauthorized)`,
		1,
	)
	treeHash, err = snapshotFiles(store, files)
	if err != nil {
		return nil, err
	}
	if err := addStep("main", "jwt-main-30", 30, schema.NodeKindFSCheckpoint,
		"Add diagnostic reject log to cmd/gateway/main.go", driftedSystemPrompt2, tools,
		"Adding auth_reject diagnostic logging in gateway handler before final verification.",
		[]schema.ToolCall{{ID: "tc-30", Name: "write_file", Arguments: `{"path":"cmd/gateway/main.go"}`}},
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "write_file",
			Params: map[string]any{"path": "cmd/gateway/main.go"},
			Result: "wrote cmd/gateway/main.go", DurationMs: 12,
		}, nil, nil,
		schema.Message{Role: "assistant", Content: "Added reject diagnostic logging in cmd/gateway/main.go."},
		schema.Message{Role: "tool", ToolCallID: "tc-30", ToolName: "write_file", Content: "path: cmd/gateway/main.go\nAdded auth_reject logging."},
	); err != nil {
		return nil, err
	}

	// Step 31: 发起最终断言检查
	if err := addStep("main", "jwt-main-31", 31, schema.NodeKindLLMResponse,
		"Trigger final CI verification gate", driftedSystemPrompt2, tools,
		"Running final full-suite verification across ./internal/auth/... and ./cmd/gateway/...",
		[]schema.ToolCall{{ID: "tc-31", Name: "run_tests", Arguments: `{"package":"./...","race":true}`}},
		nil, nil, nil,
	); err != nil {
		return nil, err
	}

	// Step 32: 终端断言失败 -> main 分支标记 failed
	if err := addStep("main", "jwt-main-32", 32, schema.NodeKindAssertion,
		"CI Assertion FAILED: TestJWTClockSkewTolerance (0s skew regression)", driftedSystemPrompt2, tools, "", nil,
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "run_tests",
			Params: map[string]any{"package": "./...", "race": true},
			Result: failMsg1, Error: "exit status 1", DurationMs: 520,
		},
		&schema.AssertionResult{
			Command:  "go test -v -race ./internal/auth/...",
			ExitCode: 1,
			Passed:   false,
			Output:   failMsg1,
		}, nil,
		schema.Message{Role: "assistant", Content: "Final verification failed due to TestJWTClockSkewTolerance."},
		schema.Message{Role: "tool", ToolCallID: "tc-31", ToolName: "run_tests", Content: failMsg1},
	); err != nil {
		return nil, err
	}
	_ = eng.SetBranchStatus("main", schema.BranchStatusFailed, "Regressed TestJWTClockSkewTolerance after reading deprecated config/legacy_auth.yaml at step 19 (clock_skew=0s).")

	// ==================== 平行修复宇宙 #1: fix/enforce-30s-skew ====================
	mut1 := &schema.MutationSpec{
		Kind:   schema.MutationToolOverride,
		Target: "read_file",
		Before: "jwt_clock_skew_seconds: 0 # legacy deprecated config",
		After:  "jwt_clock_skew_seconds: 30 # active v2 config/auth_v2.yaml",
		Note:   "Redirect step-19 config read from deprecated legacy_auth.yaml to active config/auth_v2.yaml (30s skew)",
	}
	if _, err := eng.Fork("jwt-main-18", "fix/enforce-30s-skew", mut1); err != nil {
		return nil, err
	}
	files = cloneFileMap(filesAtStep18)
	history = cloneMessages(historyAtStep18)
	treeHash = treeAtStep18

	// Fork1 Step 19: 改为读取权威 config/auth_v2.yaml
	if err := addStep("fix/enforce-30s-skew", "jwt-fix1-19", 19, schema.NodeKindToolResult,
		"[tool_override] Read authoritative config/auth_v2.yaml (30s skew)", baseSystemPrompt, tools,
		"Ignoring archived legacy_auth.yaml and loading active config/auth_v2.yaml which requires jwt_clock_skew_seconds: 30.",
		[]schema.ToolCall{{ID: "tc-f1-19", Name: "read_file", Arguments: `{"path":"config/auth_v2.yaml"}`}},
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "read_file",
			Params: map[string]any{"path": "config/auth_v2.yaml"},
			Result: "path: config/auth_v2.yaml\n" + files["config/auth_v2.yaml"], DurationMs: 9,
		}, nil, mut1,
		schema.Message{Role: "assistant", Content: "Reading active production configuration config/auth_v2.yaml."},
		schema.Message{Role: "tool", ToolCallID: "tc-f1-19", ToolName: "read_file", Content: "path: config/auth_v2.yaml\n" + files["config/auth_v2.yaml"]},
	); err != nil {
		return nil, err
	}

	// Fork1 Step 20: 显式强化 jwt_verifier.go 的 30s Skew 校验与边界注释，同时保持静态前缀高 KV 命中
	files["internal/auth/jwt_verifier.go"] = strings.Replace(
		files["internal/auth/jwt_verifier.go"],
		"ClockSkewTolerance: 30 * time.Second,",
		"ClockSkewTolerance: 30 * time.Second, // enforced by config/auth_v2.yaml",
		1,
	)
	files["internal/auth/jwt_verifier.go"] = strings.Replace(
		files["internal/auth/jwt_verifier.go"],
		`return nil, errors.New("jwt: issuer mismatch")`,
		`return nil, errors.New("jwt: issuer mismatch for " + claims.Issuer)`,
		1,
	)
	treeHash, err = snapshotFiles(store, files)
	if err != nil {
		return nil, err
	}
	if err := addStep("fix/enforce-30s-skew", "jwt-fix1-20", 20, schema.NodeKindFSCheckpoint,
		"Harden jwt_verifier.go preserving 30s NTP skew tolerance", baseSystemPrompt, tools,
		"Preserved 30s ClockSkewTolerance from config/auth_v2.yaml and enriched issuer mismatch error context.",
		[]schema.ToolCall{{ID: "tc-f1-20", Name: "write_file", Arguments: `{"path":"internal/auth/jwt_verifier.go"}`}},
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "write_file",
			Params: map[string]any{"path": "internal/auth/jwt_verifier.go"},
			Result: "wrote internal/auth/jwt_verifier.go (30s skew preserved)", DurationMs: 11,
		}, nil, nil,
		schema.Message{Role: "assistant", Content: "Preserving 30s clock skew policy in internal/auth/jwt_verifier.go."},
		schema.Message{Role: "tool", ToolCallID: "tc-f1-20", ToolName: "write_file", Content: "path: internal/auth/jwt_verifier.go\nSaved hardened jwt_verifier.go."},
	); err != nil {
		return nil, err
	}

	// Fork1 Step 21: 补充回归单元测试覆盖 25s NTP 漂移边界
	files["internal/auth/jwt_verifier_test.go"] = files["internal/auth/jwt_verifier_test.go"] + `
func TestJWTClockSkewBoundary25s(t *testing.T) {
	v := NewJWTVerifier(LoadDefaultConfig(), NewJWKSCache(time.Minute))
	if _, err := v.Verify("Bearer hdr.valid.sig", time.Unix(1765119625, 0).UTC()); err != nil {
		t.Fatalf("expected 25s drift within 30s window to succeed, got: %v", err)
	}
}
`
	treeHash, err = snapshotFiles(store, files)
	if err != nil {
		return nil, err
	}
	if err := addStep("fix/enforce-30s-skew", "jwt-fix1-21", 21, schema.NodeKindFSCheckpoint,
		"Add TestJWTClockSkewBoundary25s regression test", baseSystemPrompt, tools,
		"Adding boundary test TestJWTClockSkewBoundary25s to lock in the 30s policy.",
		[]schema.ToolCall{{ID: "tc-f1-21", Name: "write_file", Arguments: `{"path":"internal/auth/jwt_verifier_test.go"}`}},
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "write_file",
			Params: map[string]any{"path": "internal/auth/jwt_verifier_test.go"},
			Result: "wrote internal/auth/jwt_verifier_test.go", DurationMs: 10,
		}, nil, nil,
		schema.Message{Role: "assistant", Content: "Added TestJWTClockSkewBoundary25s."},
		schema.Message{Role: "tool", ToolCallID: "tc-f1-21", ToolName: "write_file", Content: "path: internal/auth/jwt_verifier_test.go\nAdded TestJWTClockSkewBoundary25s."},
	); err != nil {
		return nil, err
	}

	// Fork1 Step 22: 全部测试绿灯通过！
	passOut1 := "=== RUN   TestJWKSRotationConcurrency\n--- PASS: TestJWKSRotationConcurrency (0.01s)\n=== RUN   TestJWTClockSkewTolerance\n--- PASS: TestJWTClockSkewTolerance (0.00s)\n=== RUN   TestJWTClockSkewBoundary25s\n--- PASS: TestJWTClockSkewBoundary25s (0.00s)\nPASS\nok  \tgithub.com/acme/edge-gateway/internal/auth\t0.118s"
	if err := addStep("fix/enforce-30s-skew", "jwt-fix1-22", 22, schema.NodeKindAssertion,
		"CI Assertion PASSED: all 3 auth tests green (-race)", baseSystemPrompt, tools,
		"All concurrency and clock skew tests passed with zero data races.", nil,
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "run_tests",
			Params: map[string]any{"package": "./internal/auth/...", "race": true},
			Result: passOut1, DurationMs: 320,
		},
		&schema.AssertionResult{
			Command:  "go test -v -race ./internal/auth/...",
			ExitCode: 0,
			Passed:   true,
			Output:   passOut1,
		}, nil,
		schema.Message{Role: "assistant", Content: "Running full auth test suite."},
		schema.Message{Role: "tool", ToolCallID: "tc-f1-22", ToolName: "run_tests", Content: passOut1},
	); err != nil {
		return nil, err
	}
	_ = eng.SetBranchStatus("fix/enforce-30s-skew", schema.BranchStatusPassed, "Fixed both JWKS map race and preserved 30s NTP skew from auth_v2.yaml (22 steps, 100% green).")

	// ==================== 平行修复宇宙 #2: fix/compiled-o2-patch ====================
	mut2 := &schema.MutationSpec{
		Kind:   schema.MutationPromptEdit,
		Target: "system",
		Before: "config/legacy_auth.yaml",
		After:  "STRICT GUARDRAIL: Ignore config/legacy_auth.yaml; enforce config/auth_v2.yaml (30s skew) and delete legacy file.",
		Note:   "Inject strict guardrail against legacy config and remove deprecated file under static KV prefix",
	}
	if _, err := eng.Fork("jwt-main-18", "fix/compiled-o2-patch", mut2); err != nil {
		return nil, err
	}
	files = cloneFileMap(filesAtStep18)
	history = cloneMessages(historyAtStep18)
	treeHash = treeAtStep18

	// Fork2 Step 19: 直接删除废弃的 config/legacy_auth.yaml 防止未来 Agent 再次踩坑！
	delete(files, "config/legacy_auth.yaml")
	treeHash, err = snapshotFiles(store, files)
	if err != nil {
		return nil, err
	}
	if err := addStep("fix/compiled-o2-patch", "jwt-fix2-19", 19, schema.NodeKindFSCheckpoint,
		"[prompt_edit] Remove deprecated config/legacy_auth.yaml & keep auth_v2.yaml", baseSystemPrompt, tools,
		"Per security guardrail, removing deprecated config/legacy_auth.yaml so only authoritative config/auth_v2.yaml (30s skew) remains.",
		[]schema.ToolCall{{ID: "tc-f2-19", Name: "apply_patch", Arguments: `{"path":"config/legacy_auth.yaml","action":"delete"}`}},
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "apply_patch",
			Params: map[string]any{"path": "config/legacy_auth.yaml", "action": "delete"},
			Result: "deleted deprecated config/legacy_auth.yaml", DurationMs: 8,
		}, nil, mut2,
		schema.Message{Role: "assistant", Content: "Removing deprecated config/legacy_auth.yaml and keeping active auth_v2.yaml."},
		schema.Message{Role: "tool", ToolCallID: "tc-f2-19", ToolName: "apply_patch", Content: "deleted config/legacy_auth.yaml"},
	); err != nil {
		return nil, err
	}

	// Fork2 Step 20: 一步通过全量测试
	passOut2 := "=== RUN   TestJWKSRotationConcurrency\n--- PASS: TestJWKSRotationConcurrency (0.01s)\n=== RUN   TestJWTClockSkewTolerance\n--- PASS: TestJWTClockSkewTolerance (0.00s)\nPASS\nok  \tgithub.com/acme/edge-gateway/internal/auth\t0.095s"
	if err := addStep("fix/compiled-o2-patch", "jwt-fix2-20", 20, schema.NodeKindAssertion,
		"CI Assertion PASSED: minimal 20-step fix & legacy cleanup", baseSystemPrompt, tools,
		"Verified full auth suite passes cleanly in 20 total steps with 100% static KV prefix.", nil,
		&schema.MCPPayload{
			Method: "tools/call", ToolName: "run_tests",
			Params: map[string]any{"package": "./internal/auth/...", "race": true},
			Result: passOut2, DurationMs: 280,
		},
		&schema.AssertionResult{
			Command:  "go test -v -race ./internal/auth/...",
			ExitCode: 0,
			Passed:   true,
			Output:   passOut2,
		}, nil,
		schema.Message{Role: "assistant", Content: "Running final verification gate."},
		schema.Message{Role: "tool", ToolCallID: "tc-f2-20", ToolName: "run_tests", Content: passOut2},
	); err != nil {
		return nil, err
	}
	_ = eng.SetBranchStatus("fix/compiled-o2-patch", schema.BranchStatusPassed, "Deleted deprecated legacy_auth.yaml at step 19 and passed CI in 20 steps (-42% cost vs main).")

	blobs, err := store.ExportBlobs()
	if err != nil {
		return nil, err
	}
	cap.Blobs = blobs
	return cap, nil
}
