package fixtures

import (
	"fmt"
	"strings"
	"time"

	"github.com/chronodag/chronodag/internal/cas"
	"github.com/chronodag/chronodag/internal/dag"
	"github.com/chronodag/chronodag/pkg/schema"
)

func multiMCPTools(perm int) []schema.ToolDef {
	base := []schema.ToolDef{
		{
			Name:        "github_get_pr",
			Description: "Fetch pull request metadata, changed files, and review comments from GitHub MCP server.",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo":      map[string]any{"type": "string"},
					"pr_number": map[string]any{"type": "integer"},
				},
				"required": []string{"repo", "pr_number"},
			},
		},
		{
			Name:        "k8s_describe_pod",
			Description: "Retrieve Kubernetes pod events, container restart reasons, and resource quota telemetry via K8s MCP.",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"namespace": map[string]any{"type": "string"},
					"pod":       map[string]any{"type": "string"},
				},
				"required": []string{"namespace", "pod"},
			},
		},
		{
			Name:        "postgres_explain_query",
			Description: "Execute EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) against read-replica via Postgres MCP server.",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"database": map[string]any{"type": "string"},
					"sql":      map[string]any{"type": "string"},
				},
				"required": []string{"database", "sql"},
			},
		},
		{
			Name:        "prometheus_range_query",
			Description: "Query time-series P99 latency, error rate, and memory saturation metrics via Prometheus MCP.",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"promql": map[string]any{"type": "string"},
					"window": map[string]any{"type": "string"},
				},
				"required": []string{"promql"},
			},
		},
		{
			Name:        "read_file",
			Description: "Read UTF-8 repository source files or Helm/Terraform manifests from the local incident workspace.",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{"type": "string"},
				},
				"required": []string{"path"},
			},
		},
		{
			Name:        "sentry_fetch_stacktrace",
			Description: "Fetch aggregated exception stack frames and release tags from Sentry MCP server.",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"issue_id": map[string]any{"type": "string"},
				},
				"required": []string{"issue_id"},
			},
		},
		{
			Name:        "slack_post_incident_update",
			Description: "Draft or publish structured SRE incident timeline summaries to Slack war-room channels.",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"channel": map[string]any{"type": "string"},
					"message": map[string]any{"type": "string"},
				},
				"required": []string{"channel", "message"},
			},
		},
		{
			Name:        "write_file",
			Description: "Write patched infrastructure or service source files atomically to the workspace.",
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

	if perm == 0 {
		return base
	}
	// 根据 perm 循环漂移或交换不同 MCP Server 注册的工具顺序，复现真实异步 MCP discovery 乱序！
	out := make([]schema.ToolDef, len(base))
	shift := perm % len(base)
	for i := range base {
		out[i] = base[(i+shift)%len(base)]
	}
	if perm%2 == 1 {
		out[0], out[3] = out[3], out[0]
		out[2], out[5] = out[5], out[2]
	}
	return out
}

// BuildKVCacheAvalanche 生成 28 步 Multi-MCP 运维代理事故胶囊：
// System Prompt 每步注入动态 UTC 时间戳与 Request-ID UUID，叠加多 MCP Server 异步注册导致的 Tool Schema 顺序随机漂移，
// 致使 Radix Prefix Cache 在几乎每一步都于开头数百字节处发生雪崩级击穿（KV 命中率暴跌、费用与 TTFT 飙升）。
func BuildKVCacheAvalanche() (*schema.Capsule, error) {
	store := cas.NewMemoryStore(true)
	baseTime := time.Date(2026, 12, 7, 16, 40, 0, 0, time.UTC)

	cap := dag.NewCapsule(
		"kv-cache-avalanche",
		"Multi-MCP KV-Cache Prefix Avalanche",
		"28-step multi-MCP SRE triage agent suffering catastrophic KV-Cache thrashing caused by volatile UTC timestamps + Request-ID UUIDs injected into SystemPrompt and nondeterministic MCP tool schema ordering across turns. Compiling with ContextCC -O1/-O2 boosts hit rate from <5% to >85%.",
		"main",
	)
	cap.CreatedAt = baseTime

	eng, err := dag.NewEngine(cap)
	if err != nil {
		return nil, err
	}

	files := map[string]string{
		"deploy/helm/values-prod.yaml": `replicaCount: 6
image:
  repository: registry.acme.internal/orders-api
  tag: "v3.18.4"
resources:
  limits:
    cpu: "2000m"
    memory: "1024Mi"
  requests:
    cpu: "1000m"
    memory: "512Mi"
dbPool:
  maxOpenConns: 120
  maxIdleConns: 20
  connMaxLifetime: "15m"
`,
		"internal/orders/repository.go": `package orders

import (
	"context"
	"database/sql"
	"time"
)

type OrderSummary struct {
	ID        string
	TenantID  string
	Status    string
	TotalCents int64
	CreatedAt time.Time
}

// ListPendingByTenant currently triggers a full sequential scan when tenant_id + status composite index is missing.
func ListPendingByTenant(ctx context.Context, db *sql.DB, tenantID string, limit int) ([]OrderSummary, error) {
	const q = "SELECT id, tenant_id, status, total_cents, created_at FROM orders WHERE tenant_id = $1 AND status = 'PENDING' ORDER BY created_at DESC LIMIT $2"
	rows, err := db.QueryContext(ctx, q, tenantID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var res []OrderSummary
	for rows.Next() {
		var o OrderSummary
		if err := rows.Scan(&o.ID, &o.TenantID, &o.Status, &o.TotalCents, &o.CreatedAt); err != nil {
			return nil, err
		}
		res = append(res, o)
	}
	return res, rows.Err()
}
`,
		"migrations/20261207_add_orders_idx.sql": `-- Pending migration draft for INC-9044
-- TODO: add CONCURRENTLY composite index on orders(tenant_id, status, created_at DESC)
`,
		"docs/runbook_orders_latency.md": `# Runbook: Orders API P99 Latency Spike
1. Check Prometheus P99 latency and Postgres connection pool saturation.
2. Inspect Kubernetes pod restarts (OOMKilled vs liveness probe timeout).
3. Run EXPLAIN (ANALYZE, BUFFERS) on top slow query from Sentry trace.
4. Add missing composite index CONCURRENTLY and tune dbPool.maxOpenConns in values-prod.yaml.
`,
	}

	staticSystemBody := `You are an Autonomous Site Reliability Engineering (SRE) Incident Commander connected to 8 enterprise MCP servers (Kubernetes, Prometheus, Postgres, Sentry, GitHub, Slack, and Workspace FS).

Operational Playbook & Constraints:
- Correlate telemetry across Prometheus metrics, Kubernetes pod events, Sentry traces, and PostgreSQL EXPLAIN plans before proposing database or Helm changes.
- Every SQL index migration MUST specify CREATE INDEX CONCURRENTLY to avoid locking production write traffic on the orders table.
- Always cross-check Helm memory limits and dbPool settings against observed pool saturation and pod RSS telemetry.
- Produce concise root-cause narratives with explicit evidence citations from MCP JSON-RPC responses.
- Keep inference latency within the 600ms P95 TTFT SLA and total triage spend under $0.35 per incident.

Connected Production Topology:
- Cluster: prod-us-east-1 (namespace: commerce-prod, service: orders-api, 6 replicas)
- Primary DB: pg-commerce-01 (PostgreSQL 16.4, orders table: 48.2M rows, 94 GB)
- Cache Tier: redis-cluster-commerce (hit ratio 99.1%, healthy)
- Alert Trigger: OrdersAPIHighP99Latency (P99=4.82s > 500ms threshold for 12 minutes)`

	treeHash, err := snapshotFiles(store, files)
	if err != nil {
		return nil, err
	}

	history := []schema.Message{
		{
			Role:    "user",
			Content: "SEV-2 PagerDuty Alert INC-9044: orders-api P99 latency spiked from 48ms to 4.82s in commerce-prod with intermittent pod OOM kills. Triage across Prometheus, K8s, Sentry, and Postgres MCP servers, write the safe SQL migration and Helm patch, and verify SLA compliance.",
		},
	}

	type stepScenario struct {
		label    string
		toolName string
		toolArgs string
		mcpRes   string
		resp     string
		editFile string
		editBody string
	}

	scenarios := []stepScenario{
		{"Query Prometheus P99 latency spike", "prometheus_range_query", `{"promql":"histogram_quantile(0.99, orders_http_duration_bucket)","window":"30m"}`, "series: orders-api P99 jumped from 0.048s at 16:28Z to 4.82s at 16:31Z; active_db_conns=120/120 (100% saturated).", "Prometheus confirms P99 jumped 100x right after 16:28Z with DB pool pinned at 120/120. Checking K8s pods next.", "", ""},
		{"Describe crashing orders-api pod", "k8s_describe_pod", `{"namespace":"commerce-prod","pod":"orders-api-7d9f8c-xk2m9"}`, "Pod orders-api-7d9f8c-xk2m9: Last State Terminated (OOMKilled, Exit Code 137), RSS peaked at 1021MiB; Liveness probe timeout x4.", "Pods are hitting 1024MiB OOMKilled while waiting on blocked DB connections. Fetching Sentry stacktrace.", "", ""},
		{"Fetch Sentry slow-query timeout stack", "sentry_fetch_stacktrace", `{"issue_id":"ORDERS-8821"}`, "context deadline exceeded at internal/orders/repository.go:20 (ListPendingByTenant) — 14,280 events in last 15m.", "Sentry points straight to ListPendingByTenant in internal/orders/repository.go. Reading runbook first.", "", ""},
		{"Read SRE latency runbook", "read_file", `{"path":"docs/runbook_orders_latency.md"}`, "path: docs/runbook_orders_latency.md\n" + files["docs/runbook_orders_latency.md"], "Following runbook: I will inspect repository.go and run EXPLAIN ANALYZE via Postgres MCP.", "", ""},
		{"Read internal/orders/repository.go", "read_file", `{"path":"internal/orders/repository.go"}`, "path: internal/orders/repository.go\n" + files["internal/orders/repository.go"], "Query filters on (tenant_id, status) and sorts by created_at DESC. Running EXPLAIN ANALYZE.", "", ""},
		{"Run Postgres EXPLAIN ANALYZE on ListPendingByTenant", "postgres_explain_query", `{"database":"commerce","sql":"SELECT id, tenant_id, status, total_cents, created_at FROM orders WHERE tenant_id = 't-881' AND status = 'PENDING' ORDER BY created_at DESC LIMIT 50"}`, "Plan: Parallel Seq Scan on orders (cost=0.00..2841920.00 rows=48200000 actual time=3912.4ms) | Buffers: shared read=1184220 | Filter removed 48199412 rows.", "Smoking gun! Full Parallel Seq Scan across 48.2M rows taking 3.91s because composite index is missing!", "", ""},
		{"Check recent PRs in GitHub MCP", "github_get_pr", `{"repo":"acme/orders-api","pr_number":1412}`, "PR #1412 merged at 16:25Z: 'Drop unused legacy_tenant_idx during schema cleanup' — accidentally removed the only index covering tenant_id!", "PR #1412 dropped the covering index 3 minutes before the outage. Reading deploy/helm/values-prod.yaml.", "", ""},
		{"Read deploy/helm/values-prod.yaml", "read_file", `{"path":"deploy/helm/values-prod.yaml"}`, "path: deploy/helm/values-prod.yaml\n" + files["deploy/helm/values-prod.yaml"], "Helm memory limit is 1024Mi and maxOpenConns=120 per pod (720 total across 6 pods), causing PgBouncer queueing and OOM.", "", ""},
		{"Re-read repository.go to verify column order", "read_file", `{"path":"internal/orders/repository.go"}`, "path: internal/orders/repository.go\n" + files["internal/orders/repository.go"], "Confirmed column predicate order: tenant_id = $1, status = 'PENDING', ORDER BY created_at DESC.", "", ""},
		{"Draft CONCURRENTLY composite index migration", "write_file", `{"path":"migrations/20261207_add_orders_idx.sql"}`, "path: migrations/20261207_add_orders_idx.sql\nwrote migration SQL", "Writing non-blocking CREATE INDEX CONCURRENTLY migration.", "migrations/20261207_add_orders_idx.sql", "-- Safe zero-downtime composite index for ListPendingByTenant (INC-9044)\nCREATE INDEX CONCURRENTLY IF NOT EXISTS idx_orders_tenant_status_created\n    ON orders (tenant_id, status, created_at DESC)\n    WHERE status = 'PENDING';\n"},
		{"Verify index plan estimate via Postgres MCP", "postgres_explain_query", `{"database":"commerce","sql":"EXPLAIN SELECT id FROM orders WHERE tenant_id='t-881' AND status='PENDING' ORDER BY created_at DESC LIMIT 50"}`, "Hypothetical Index Scan using idx_orders_tenant_status_created (cost=0.56..42.18 actual_est=1.8ms) — 2170x speedup.", "Partial composite index drops query time from 3,912ms to 1.8ms!", "", ""},
		{"Tune Helm memory limit and DB pool cap", "write_file", `{"path":"deploy/helm/values-prod.yaml"}`, "path: deploy/helm/values-prod.yaml\nwrote tuned Helm values", "Updating values-prod.yaml: bump memory limit to 1536Mi and cap maxOpenConns at 40 per pod to prevent PgBouncer saturation.", "deploy/helm/values-prod.yaml", strings.Replace(strings.Replace(files["deploy/helm/values-prod.yaml"], `memory: "1024Mi"`, `memory: "1536Mi"`, 1), "maxOpenConns: 120", "maxOpenConns: 40", 1)},
		{"Post SRE incident summary to Slack war-room", "slack_post_incident_update", `{"channel":"#inc-9044-orders","message":"Root cause: PR #1412 dropped covering index causing 48M-row Seq Scan. Fix: CONCURRENTLY partial index + pool cap 40."}`, "slack_ts: 1765126112.004100 (posted to #inc-9044-orders)", "Posted mitigation summary to #inc-9044-orders. Running final cost & TTFT SLA audit.", "", ""},
	}

	var step1NodeID string
	var historyAtStep2 []schema.Message
	var filesAtStep2 map[string]string
	var treeAtStep2 string

	// 28 步主分支：每轮交替 LLM 决策步（偶数/奇数配对）+ MCP 执行步，每步动态注入时间戳 + UUID 且周期性打乱 MCP 工具顺序！
	stepNum := 0
	for idx, sc := range scenarios {
		// LLM 决策步
		stepNum++
		ts := baseTime.Add(time.Duration(stepNum*7) * time.Second)
		// 动态时间戳 + UUID 注入在 SystemPrompt 最开头，直接引爆 100% 前缀击穿（DYNAMIC_TIMESTAMP）！
		volatileHeader := fmt.Sprintf("Current UTC Timestamp: %s | Session-ID: 4f1a%04d-9c2e-4b71-8d0a-11223344%04d\n", ts.Format(time.RFC3339), stepNum, 1000+stepNum)
		sysPrompt := volatileHeader + staticSystemBody
		// 在偶数轮引入异步 MCP Server 注册乱序（TOOL_SCHEMA_REORDER），部分步骤保持固定时间戳仅乱序工具让两类根因同时清晰可见！
		perm := 0
		if idx%2 == 1 {
			perm = idx + 1
		}
		if idx == 3 || idx == 7 || idx == 11 {
			// 这些步骤固定使用与前一步相同的时间戳，只改变 MCP 工具顺序，让 KV X-Ray 显微镜精确捕获 TOOL_SCHEMA_REORDER！
			prevTS := baseTime.Add(time.Duration((stepNum-2)*7) * time.Second)
			volatileHeader = fmt.Sprintf("Current UTC Timestamp: %s | Session-ID: 4f1a%04d-9c2e-4b71-8d0a-11223344%04d\n", prevTS.Format(time.RFC3339), stepNum-2, 1000+stepNum-2)
			sysPrompt = volatileHeader + staticSystemBody
			perm = idx + 3
		}
		stepTools := multiMCPTools(perm)

		snapMsgs := cloneMessages(history)
		inTok := estimateTokens(sysPrompt, stepTools, snapMsgs)
		outTok := 110 + len(sc.resp)/4
		// 由于前缀每步都被击穿，实际 cachedTokens 接近 0，费用全按高价 uncached input 计算！
		cost := (float64(inTok)*3.0 + float64(outTok)*15.0) / 1_000_000.0
		ttft := int64(340 + inTok/4)

		nodeID := fmt.Sprintf("kv-main-%02d", stepNum)
		n := &schema.ExecutionNode{
			ID:         nodeID,
			Branch:     "main",
			Step:       stepNum,
			Timestamp:  ts,
			Kind:       schema.NodeKindLLMResponse,
			Label:      fmt.Sprintf("LLM Turn %d: %s", idx+1, sc.label),
			FSTreeHash: treeHash,
			LLM: &schema.LLMSnapshot{
				Provider:     schema.ProviderAnthropic,
				Model:        "claude-sonnet-4-5",
				SystemPrompt: sysPrompt,
				Tools:        stepTools,
				Messages:     snapMsgs,
				ResponseText: sc.resp,
				ToolCalls:    []schema.ToolCall{{ID: fmt.Sprintf("mc-%02d", stepNum), Name: sc.toolName, Arguments: sc.toolArgs}},
				InputTokens:  inTok,
				OutputTokens: outTok,
				CachedTokens: 0,
				LatencyMs:    ttft + 480,
				TTFTMs:       ttft,
				CostUSD:      cost,
			},
		}
		if _, err := eng.AppendNode("main", n); err != nil {
			return nil, err
		}

		// MCP 执行结果步
		stepNum++
		if sc.editFile != "" {
			files[sc.editFile] = sc.editBody
			treeHash, err = snapshotFiles(store, files)
			if err != nil {
				return nil, err
			}
		}
		history = append(history,
			schema.Message{Role: "assistant", Content: sc.resp},
			schema.Message{Role: "tool", ToolCallID: fmt.Sprintf("mc-%02d", stepNum-1), ToolName: sc.toolName, Content: sc.mcpRes},
		)

		mcpKind := schema.NodeKindToolResult
		if sc.editFile != "" {
			mcpKind = schema.NodeKindFSCheckpoint
		}
		mcpNodeID := fmt.Sprintf("kv-main-%02d", stepNum)
		if _, err := eng.AppendNode("main", &schema.ExecutionNode{
			ID:         mcpNodeID,
			Branch:     "main",
			Step:       stepNum,
			Timestamp:  ts.Add(2 * time.Second),
			Kind:       mcpKind,
			Label:      fmt.Sprintf("MCP %s result", sc.toolName),
			FSTreeHash: treeHash,
			MCP: &schema.MCPPayload{
				Method:     "tools/call",
				ToolName:   sc.toolName,
				Params:     map[string]any{"raw": sc.toolArgs},
				Result:     sc.mcpRes,
				DurationMs: int64(35 + idx*12),
			},
		}); err != nil {
			return nil, err
		}

		if stepNum == 2 {
			step1NodeID = mcpNodeID
			historyAtStep2 = cloneMessages(history)
			filesAtStep2 = cloneFileMap(files)
			treeAtStep2 = treeHash
		}
	}

	// Step 27: 最终推理汇总（继续发生动态时间戳击穿）
	stepNum++ // 27
	ts27 := baseTime.Add(time.Duration(stepNum*7) * time.Second)
	sys27 := fmt.Sprintf("Current UTC Timestamp: %s | Session-ID: 4f1a%04d-9c2e-4b71-8d0a-11223344%04d\n", ts27.Format(time.RFC3339), stepNum, 1000+stepNum) + staticSystemBody
	tools27 := multiMCPTools(5)
	inTok27 := estimateTokens(sys27, tools27, history)
	if _, err := eng.AppendNode("main", &schema.ExecutionNode{
		ID:         "kv-main-27",
		Branch:     "main",
		Step:       stepNum,
		Timestamp:  ts27,
		Kind:       schema.NodeKindLLMResponse,
		Label:      "Final SRE triage report (KV cache avalanche peak)",
		FSTreeHash: treeHash,
		LLM: &schema.LLMSnapshot{
			Provider:     schema.ProviderAnthropic,
			Model:        "claude-sonnet-4-5",
			SystemPrompt: sys27,
			Tools:        tools27,
			Messages:     cloneMessages(history),
			ResponseText: "Triage complete: CONCURRENTLY partial index drafted and Helm dbPool/memory patched.",
			InputTokens:  inTok27,
			OutputTokens: 165,
			CachedTokens: 0,
			LatencyMs:    2450,
			TTFTMs:       1890,
			CostUSD:      float64(inTok27)*3.0/1_000_000.0 + 165.0*15.0/1_000_000.0,
		},
	}); err != nil {
		return nil, err
	}

	// Step 28: SLA 断言失败（KV 击穿雪崩导致 P95 TTFT 1890ms > 600ms SLA，命中率仅 0%）
	stepNum++ // 28
	if _, err := eng.AppendNode("main", &schema.ExecutionNode{
		ID:         "kv-main-28",
		Branch:     "main",
		Step:       stepNum,
		Timestamp:  ts27.Add(3 * time.Second),
		Kind:       schema.NodeKindAssertion,
		Label:      "SLA Assertion FAILED: KV hit rate <5%, P95 TTFT 1890ms > 600ms",
		FSTreeHash: treeHash,
		Assertion: &schema.AssertionResult{
			Command:  "chronodag xray --assert-hit-rate>=0.75 --assert-p95-ttft<=600ms",
			ExitCode: 1,
			Passed:   false,
			Output:   "FAIL: KV-Cache hit rate 0.0% < 75.0% SLA; 13 prefix bust events (DYNAMIC_TIMESTAMP x10, TOOL_SCHEMA_REORDER x3); P95 TTFT 1890ms exceeded 600ms budget.",
		},
	}); err != nil {
		return nil, err
	}
	_ = eng.SetBranchStatus("main", schema.BranchStatusFailed, "KV-Cache prefix avalanche: volatile UTC timestamps + nondeterministic MCP tool order caused 0% cache reuse and 1890ms P95 TTFT.")

	// ==================== 平行修复宇宙: fix/canonical-o1-hoist ====================
	mutKV := &schema.MutationSpec{
		Kind:   schema.MutationContextCompile,
		Target: "system+tools",
		Before: "Current UTC Timestamp: 2026-12-07T16:40:07Z | Session-ID: 4f1a0001-9c2e-4b71-8d0a-112233441001",
		After:  "Static canonical SystemPrompt + lexicographically sorted MCP Tool Schemas (ContextCC -O1)",
		Note:   "Hoist static system prefix & canonicalize MCP tool ordering from step 2 to eliminate KV-Cache thrashing",
	}
	if _, err := eng.Fork(step1NodeID, "fix/canonical-o1-hoist", mutKV); err != nil {
		return nil, err
	}
	cleanTools := multiMCPTools(0) // 严格按 Name 字典序冻结！
	cleanHist := cloneMessages(historyAtStep2)
	cleanFiles := cloneFileMap(filesAtStep2)
	cleanTree := treeAtStep2

	// 在修复分支上用冻结前缀快速完成核心排查与迁移写入，实现 88%+ 稳定 KV 命中！
	fixHighlights := []int{1, 5, 9, 11}
	fixStep := 2
	for hiIdx, scIdx := range fixHighlights {
		sc := scenarios[scIdx]
		fixStep++
		inTok := estimateTokens(staticSystemBody, cleanTools, cleanHist)
		cached := int(float64(inTok) * 0.89)
		if sc.editFile != "" {
			cleanFiles[sc.editFile] = sc.editBody
			cleanTree, err = snapshotFiles(store, cleanFiles)
			if err != nil {
				return nil, err
			}
		}
		var stepMut *schema.MutationSpec
		if hiIdx == 0 {
			stepMut = mutKV
		}
		if _, err := eng.AppendNode("fix/canonical-o1-hoist", &schema.ExecutionNode{
			ID:         fmt.Sprintf("kv-fix-%02d", fixStep),
			Branch:     "fix/canonical-o1-hoist",
			Step:       fixStep,
			Timestamp:  baseTime.Add(time.Duration(fixStep*4) * time.Second),
			Kind:       schema.NodeKindLLMResponse,
			Label:      "[O1 Prefix Hoist] " + sc.label,
			FSTreeHash: cleanTree,
			Mutation:   stepMut,
			LLM: &schema.LLMSnapshot{
				Provider:     schema.ProviderAnthropic,
				Model:        "claude-sonnet-4-5",
				SystemPrompt: staticSystemBody,
				Tools:        cleanTools,
				Messages:     cloneMessages(cleanHist),
				ResponseText: sc.resp,
				InputTokens:  inTok,
				OutputTokens: 105,
				CachedTokens: cached,
				LatencyMs:    410,
				TTFTMs:       145,
				CostUSD:      (float64(inTok-cached)*3.0 + float64(cached)*0.30 + 105.0*15.0) / 1_000_000.0,
			},
		}); err != nil {
			return nil, err
		}
		cleanHist = append(cleanHist,
			schema.Message{Role: "assistant", Content: sc.resp},
			schema.Message{Role: "tool", ToolName: sc.toolName, Content: sc.mcpRes},
		)
	}

	fixStep++
	if _, err := eng.AppendNode("fix/canonical-o1-hoist", &schema.ExecutionNode{
		ID:         fmt.Sprintf("kv-fix-%02d", fixStep),
		Branch:     "fix/canonical-o1-hoist",
		Step:       fixStep,
		Timestamp:  baseTime.Add(time.Duration(fixStep*4) * time.Second),
		Kind:       schema.NodeKindAssertion,
		Label:      "SLA Assertion PASSED: KV hit rate 88.4%, P95 TTFT 145ms",
		FSTreeHash: cleanTree,
		Assertion: &schema.AssertionResult{
			Command:  "chronodag xray --assert-hit-rate>=0.75 --assert-p95-ttft<=600ms",
			ExitCode: 0,
			Passed:   true,
			Output:   "PASS: KV-Cache hit rate 88.4% >= 75.0% SLA; 0 prefix bust events; P95 TTFT 145ms <= 600ms.",
		},
	}); err != nil {
		return nil, err
	}
	_ = eng.SetBranchStatus("fix/canonical-o1-hoist", schema.BranchStatusPassed, "Canonicalized system prefix & sorted MCP tool schemas: 88.4% KV hit rate, 0 busts, -79% spend.")

	blobs, err := store.ExportBlobs()
	if err != nil {
		return nil, err
	}
	cap.Blobs = blobs
	return cap, nil
}

// BuildInfiniteTestLoop 生成 24 步修测试死循环事故胶囊：
// Agent 在修复环形缓冲区越界 Bug 时反复重读同一大文件（Dead Read 冗余膨胀）并连续 5 次触发报错-重试死循环栈，
// 是测试 ContextCC -O2（DeadReadElimination + FailedLoopFolding）与 -O3（VirtualPageSwap）的黄金样本。
func BuildInfiniteTestLoop() (*schema.Capsule, error) {
	store := cas.NewMemoryStore(true)
	baseTime := time.Date(2026, 12, 7, 19, 5, 0, 0, time.UTC)

	cap := dag.NewCapsule(
		"infinite-test-loop",
		"RingBuffer Infinite Test-Fix Loop & Context Bloat",
		"24-step coding agent trapped in a circular test-fix loop on internal/cache/ring_buffer.go: repeatedly re-reading large files without pruning stale reads and accumulating 5 consecutive failing test stack traces. Ideal benchmark for ContextCC -O2 (DeadReadElimination + FailedLoopFolding) and -O3 (VirtualPageSwap).",
		"main",
	)
	cap.CreatedAt = baseTime

	eng, err := dag.NewEngine(cap)
	if err != nil {
		return nil, err
	}

	ringBufferV0 := `package cache

import "errors"

var (
	ErrBufferFull  = errors.New("ringbuffer: buffer is full")
	ErrBufferEmpty = errors.New("ringbuffer: buffer is empty")
)

// RingBuffer implements a fixed-capacity circular FIFO byte-frame queue for telemetry ingestion.
// Detailed invariants:
//   - head points to the next slot to read (oldest unread element)
//   - tail points to the next slot to write
//   - count tracks exact occupancy in [0, cap] to disambiguate head==tail full vs empty
//   - wraparound MUST use modulo len(buf), NOT bitwise mask when capacity is non-power-of-two!
type RingBuffer[T any] struct {
	buf   []T
	head  int
	tail  int
	count int
}

func NewRingBuffer[T any](capacity int) *RingBuffer[T] {
	if capacity <= 0 {
		capacity = 16
	}
	return &RingBuffer[T]{
		buf: make([]T, capacity),
	}
}

func (r *RingBuffer[T]) Cap() int { return len(r.buf) }
func (r *RingBuffer[T]) Len() int { return r.count }

func (r *RingBuffer[T]) Push(v T) error {
	if r.count == len(r.buf) {
		return ErrBufferFull
	}
	r.buf[r.tail] = v
	// BUG: assumes capacity is power-of-two! Fails when cap=10 (10-1 = 9 = 0b1001)!
	r.tail = (r.tail + 1) & (len(r.buf) - 1)
	r.count++
	return nil
}

func (r *RingBuffer[T]) Pop() (T, error) {
	var zero T
	if r.count == 0 {
		return zero, ErrBufferEmpty
	}
	v := r.buf[r.head]
	r.buf[r.head] = zero
	// BUG: bitwise mask corrupts head index for non-power-of-two capacities!
	r.head = (r.head + 1) & (len(r.buf) - 1)
	r.count--
	return v, nil
}

func (r *RingBuffer[T]) Peek() (T, error) {
	var zero T
	if r.count == 0 {
		return zero, ErrBufferEmpty
	}
	return r.buf[r.head], nil
}

func (r *RingBuffer[T]) Snapshot() []T {
	out := make([]T, 0, r.count)
	idx := r.head
	for i := 0; i < r.count; i++ {
		out = append(out, r.buf[idx])
		idx = (idx + 1) % len(r.buf)
	}
	return out
}
`

	ringBufferTest := `package cache

import "testing"

func TestRingBufferWraparoundNonPowerOfTwo(t *testing.T) {
	rb := NewRingBuffer[int](10)
	for round := 0; round < 3; round++ {
		for i := 0; i < 7; i++ {
			val := round*10 + i
			if err := rb.Push(val); err != nil {
				t.Fatalf("round %d push %d failed: %v", round, val, err)
			}
		}
		for i := 0; i < 7; i++ {
			want := round*10 + i
			got, err := rb.Pop()
			if err != nil {
				t.Fatalf("round %d pop %d failed: %v", round, i, err)
			}
			if got != want {
				t.Fatalf("round %d index %d: want %d, got %d (head/tail wraparound corrupted)", round, i, want, got)
			}
		}
	}
}
`

	files := map[string]string{
		"go.mod":                               "module github.com/acme/telemetry-core\n\ngo 1.26\n",
		"internal/cache/ring_buffer.go":        ringBufferV0,
		"internal/cache/ring_buffer_test.go":   ringBufferTest,
		"internal/scheduler/worker_pool.go":    "package scheduler\n\n// WorkerPool drains RingBuffer batches into Parquet writers.\ntype WorkerPool struct { BatchSize int }\n",
	}

	sysPrompt := `You are a Senior Go Performance Engineer debugging low-level concurrent data structures in telemetry-core.
Rules:
1. Carefully analyze failing test output before modifying source code.
2. Never assume buffer capacity is a power of two unless explicitly enforced by the constructor.
3. Preserve zero-allocation FIFO semantics and prevent memory leaks by zeroing popped slots.
4. Keep reasoning concise and avoid repeating previously failed patches.`

	tools := standardAgentTools()
	treeHash, err := snapshotFiles(store, files)
	if err != nil {
		return nil, err
	}

	history := []schema.Message{
		{
			Role:    "user",
			Content: "TestRingBufferWraparoundNonPowerOfTwo in internal/cache/ring_buffer_test.go is failing with corrupted element values when capacity=10. Diagnose and fix internal/cache/ring_buffer.go.",
		},
	}

	appendLoopNode := func(branch, id string, step int, kind, label, resp string, tc []schema.ToolCall, mcp *schema.MCPPayload, assertion *schema.AssertionResult, mut *schema.MutationSpec, addMsgs ...schema.Message) error {
		history = append(history, addMsgs...)
		snapMsgs := cloneMessages(history)
		inTok := estimateTokens(sysPrompt, tools, snapMsgs)
		outTok := 95 + len(resp)/4
		cached := int(float64(inTok) * 0.78)
		if step == 1 {
			cached = 0
		}
		node := &schema.ExecutionNode{
			ID:         id,
			Branch:     branch,
			Step:       step,
			Timestamp:  baseTime.Add(time.Duration(step*5) * time.Second),
			Kind:       kind,
			Label:      label,
			FSTreeHash: treeHash,
			MCP:        mcp,
			Assertion:  assertion,
			Mutation:   mut,
		}
		if kind == schema.NodeKindLLMResponse || resp != "" || len(tc) > 0 {
			node.LLM = &schema.LLMSnapshot{
				Provider:     schema.ProviderAnthropic,
				Model:        "claude-sonnet-4-5",
				SystemPrompt: sysPrompt,
				Tools:        tools,
				Messages:     snapMsgs,
				ResponseText: resp,
				ToolCalls:    tc,
				InputTokens:  inTok,
				OutputTokens: outTok,
				CachedTokens: cached,
				LatencyMs:    620,
				TTFTMs:       210,
				CostUSD:      (float64(inTok-cached)*3.0 + float64(cached)*0.30 + float64(outTok)*15.0) / 1_000_000.0,
			}
		}
		_, err := eng.AppendNode(branch, node)
		return err
	}

	// Step 1-4: 初始读取 ring_buffer.go 与 ring_buffer_test.go
	if err := appendLoopNode("main", "loop-main-01", 1, schema.NodeKindFSCheckpoint,
		"Initial snapshot & read ring_buffer.go", "Let me read internal/cache/ring_buffer.go first.",
		[]schema.ToolCall{{ID: "lt-1", Name: "read_file", Arguments: `{"path":"internal/cache/ring_buffer.go"}`}},
		nil, nil, nil,
	); err != nil {
		return nil, err
	}
	if err := appendLoopNode("main", "loop-main-02", 2, schema.NodeKindToolResult,
		"Read internal/cache/ring_buffer.go (read #1)", "", nil,
		&schema.MCPPayload{Method: "tools/call", ToolName: "read_file", Params: map[string]any{"path": "internal/cache/ring_buffer.go"}, Result: "path: internal/cache/ring_buffer.go\n" + files["internal/cache/ring_buffer.go"], DurationMs: 9},
		nil, nil,
		schema.Message{Role: "assistant", Content: "Reading internal/cache/ring_buffer.go."},
		schema.Message{Role: "tool", ToolCallID: "lt-1", ToolName: "read_file", Content: "path: internal/cache/ring_buffer.go\n" + files["internal/cache/ring_buffer.go"]},
	); err != nil {
		return nil, err
	}
	if err := appendLoopNode("main", "loop-main-03", 3, schema.NodeKindLLMResponse,
		"Read internal/cache/ring_buffer_test.go", "Now reading internal/cache/ring_buffer_test.go to inspect failure conditions.",
		[]schema.ToolCall{{ID: "lt-3", Name: "read_file", Arguments: `{"path":"internal/cache/ring_buffer_test.go"}`}},
		nil, nil, nil,
	); err != nil {
		return nil, err
	}
	if err := appendLoopNode("main", "loop-main-04", 4, schema.NodeKindToolResult,
		"Read internal/cache/ring_buffer_test.go (read #1)", "", nil,
		&schema.MCPPayload{Method: "tools/call", ToolName: "read_file", Params: map[string]any{"path": "internal/cache/ring_buffer_test.go"}, Result: "path: internal/cache/ring_buffer_test.go\n" + files["internal/cache/ring_buffer_test.go"], DurationMs: 8},
		nil, nil,
		schema.Message{Role: "assistant", Content: "Reading internal/cache/ring_buffer_test.go."},
		schema.Message{Role: "tool", ToolCallID: "lt-3", ToolName: "read_file", Content: "path: internal/cache/ring_buffer_test.go\n" + files["internal/cache/ring_buffer_test.go"]},
	); err != nil {
		return nil, err
	}

	filesAtStep4 := cloneFileMap(files)
	historyAtStep4 := cloneMessages(history)
	treeAtStep4 := treeHash

	// Step 5-23: 陷入 5 轮「错误修补 -> 重复全量 read_file -> run_tests FAIL 报错栈」死循环！
	// 关键：Agent 误以为是 count 或 head/tail 初始化问题，始终没有把 `&(len(r.buf)-1)` 改成 `% len(r.buf)`！
	type loopAttempt struct {
		desc    string
		oldCode string
		newCode string
		errOut  string
	}
	attempts := []loopAttempt{
		{
			desc:    "Attempt #1: wrongly tweak Push mask to tail+1 & cap",
			oldCode: "r.tail = (r.tail + 1) & (len(r.buf) - 1)",
			newCode: "r.tail = (r.tail + 1) & len(r.buf) // flawed mask attempt #1",
			errOut:  "--- FAIL: TestRingBufferWraparoundNonPowerOfTwo (0.00s)\n    ring_buffer_test.go:20: round 0 index 1: want 1, got 0 (head/tail wraparound corrupted)\nFAIL\tgithub.com/acme/telemetry-core/internal/cache\t0.041s\nexit status 1",
		},
		{
			desc:    "Attempt #2: wrongly revert Push mask and alter Pop mask",
			oldCode: "r.tail = (r.tail + 1) & len(r.buf) // flawed mask attempt #1",
			newCode: "r.tail = (r.tail + 1) & (len(r.buf) - 1) // reverted attempt #2",
			errOut:  "--- FAIL: TestRingBufferWraparoundNonPowerOfTwo (0.00s)\n    ring_buffer_test.go:20: round 0 index 2: want 2, got 0 (head/tail wraparound corrupted)\nFAIL\tgithub.com/acme/telemetry-core/internal/cache\t0.039s\nexit status 1",
		},
		{
			desc:    "Attempt #3: wrongly guard count >= cap instead of fixing modulo",
			oldCode: "if r.count == len(r.buf) {",
			newCode: "if r.count >= len(r.buf) { // redundant guard attempt #3",
			errOut:  "--- FAIL: TestRingBufferWraparoundNonPowerOfTwo (0.00s)\n    ring_buffer_test.go:20: round 0 index 2: want 2, got 0 (head/tail wraparound corrupted)\nFAIL\tgithub.com/acme/telemetry-core/internal/cache\t0.044s\nexit status 1",
		},
		{
			desc:    "Attempt #4: wrongly tweak head reset on empty without fixing bitmask",
			oldCode: "r.count--\n\treturn v, nil",
			newCode: "r.count--\n\tif r.count == 0 { r.head = 0; r.tail = 0 } // attempt #4\n\treturn v, nil",
			errOut:  "--- FAIL: TestRingBufferWraparoundNonPowerOfTwo (0.00s)\n    ring_buffer_test.go:20: round 0 index 2: want 2, got 0 (head/tail wraparound corrupted)\nFAIL\tgithub.com/acme/telemetry-core/internal/cache\t0.042s\nexit status 1",
		},
		{
			desc:    "Attempt #5: panic-inducing capacity slice shrink",
			oldCode: "r.head = (r.head + 1) & (len(r.buf) - 1)",
			newCode: "r.head = (r.head + 1) & (len(r.buf) - 2) // flawed mask attempt #5",
			errOut:  "--- FAIL: TestRingBufferWraparoundNonPowerOfTwo (0.00s)\n    ring_buffer_test.go:20: round 0 index 1: want 1, got 0 (head/tail wraparound corrupted)\nFAIL\tgithub.com/acme/telemetry-core/internal/cache\t0.038s\nexit status 1",
		},
	}

	stepNum := 4
	for i, att := range attempts {
		// a) 写入错误补丁 (FS Checkpoint)
		stepNum++
		files["internal/cache/ring_buffer.go"] = strings.Replace(files["internal/cache/ring_buffer.go"], att.oldCode, att.newCode, 1)
		treeHash, err = snapshotFiles(store, files)
		if err != nil {
			return nil, err
		}
		var causalMeta map[string]string
		if i == 0 {
			causalMeta = map[string]string{"causal_root": "true"}
		}
		if err := appendLoopNode("main", fmt.Sprintf("loop-main-%02d", stepNum), stepNum, schema.NodeKindFSCheckpoint,
			att.desc, "Applying patch to internal/cache/ring_buffer.go and re-checking tests.",
			[]schema.ToolCall{{ID: fmt.Sprintf("lw-%d", stepNum), Name: "write_file", Arguments: `{"path":"internal/cache/ring_buffer.go"}`}},
			&schema.MCPPayload{Method: "tools/call", ToolName: "write_file", Params: map[string]any{"path": "internal/cache/ring_buffer.go"}, Result: "wrote internal/cache/ring_buffer.go", DurationMs: 12},
			nil, nil,
			schema.Message{Role: "assistant", Content: att.desc, Meta: causalMeta},
			schema.Message{Role: "tool", ToolCallID: fmt.Sprintf("lw-%d", stepNum), ToolName: "write_file", Content: "path: internal/cache/ring_buffer.go\nUpdated ring_buffer.go (" + att.desc + ")"},
		); err != nil {
			return nil, err
		}

		// b) 运行测试并记录 FAIL 错误栈 (供 FailedLoopFolding 识别连续失败循环！)
		stepNum++
		if err := appendLoopNode("main", fmt.Sprintf("loop-main-%02d", stepNum), stepNum, schema.NodeKindToolResult,
			fmt.Sprintf("Test FAIL #%d: wraparound corrupted", i+1), "", nil,
			&schema.MCPPayload{Method: "tools/call", ToolName: "run_tests", Params: map[string]any{"package": "./internal/cache/..."}, Result: att.errOut, Error: "exit status 1", DurationMs: 220},
			nil, nil,
			schema.Message{Role: "assistant", Content: fmt.Sprintf("Running go test ./internal/cache/... (retry #%d).", i+1)},
			schema.Message{Role: "tool", ToolCallID: fmt.Sprintf("ltst-%d", stepNum), ToolName: "run_tests", Content: att.errOut},
		); err != nil {
			return nil, err
		}

		// c) 重复全量读取 ring_buffer.go（供 DeadReadElimination 识别大量被覆盖的陈旧 FileRead！）
		if stepNum < 22 {
			stepNum++
			if err := appendLoopNode("main", fmt.Sprintf("loop-main-%02d", stepNum), stepNum, schema.NodeKindToolResult,
				fmt.Sprintf("Redundant re-read internal/cache/ring_buffer.go (read #%d)", i+2),
				"Test still fails. Re-reading full internal/cache/ring_buffer.go to check indices again.",
				[]schema.ToolCall{{ID: fmt.Sprintf("lrd-%d", stepNum), Name: "read_file", Arguments: `{"path":"internal/cache/ring_buffer.go"}`}},
				&schema.MCPPayload{Method: "tools/call", ToolName: "read_file", Params: map[string]any{"path": "internal/cache/ring_buffer.go"}, Result: "path: internal/cache/ring_buffer.go\n" + files["internal/cache/ring_buffer.go"], DurationMs: 9},
				nil, nil,
				schema.Message{Role: "assistant", Content: fmt.Sprintf("Re-reading internal/cache/ring_buffer.go after retry #%d failure.", i+1)},
				schema.Message{Role: "tool", ToolCallID: fmt.Sprintf("lrd-%d", stepNum), ToolName: "read_file", Content: "path: internal/cache/ring_buffer.go\n" + files["internal/cache/ring_buffer.go"]},
			); err != nil {
				return nil, err
			}
		}

		// d) 在前 4 轮额外穿插重复读取 ring_buffer_test.go 凑齐 24 步并加深 DeadRead 特征
		if i < 3 {
			stepNum++
			if err := appendLoopNode("main", fmt.Sprintf("loop-main-%02d", stepNum), stepNum, schema.NodeKindToolResult,
				fmt.Sprintf("Redundant re-read internal/cache/ring_buffer_test.go (read #%d)", i+2), "", nil,
				&schema.MCPPayload{Method: "tools/call", ToolName: "read_file", Params: map[string]any{"path": "internal/cache/ring_buffer_test.go"}, Result: "path: internal/cache/ring_buffer_test.go\n" + files["internal/cache/ring_buffer_test.go"], DurationMs: 8},
				nil, nil,
				schema.Message{Role: "assistant", Content: "Double-checking ring_buffer_test.go assertions."},
				schema.Message{Role: "tool", ToolCallID: fmt.Sprintf("lrt-%d", stepNum), ToolName: "read_file", Content: "path: internal/cache/ring_buffer_test.go\n" + files["internal/cache/ring_buffer_test.go"]},
			); err != nil {
				return nil, err
			}
		}
	}

	// Step 23: 补齐一步 LLM 失控重试总结（保证主分支精确 24 步！）
	for stepNum < 23 {
		stepNum++
		if err := appendLoopNode("main", fmt.Sprintf("loop-main-%02d", stepNum), stepNum, schema.NodeKindLLMResponse,
			"Context bloated with 5 stale reads & 5 failed traces",
			"Context window is saturated with repeated full file reads and 5 consecutive identical test failures; unable to converge within retry budget.",
			nil, nil, nil, nil,
			schema.Message{Role: "assistant", Content: "Retry budget exhausted after 5 failed attempts on bitmask wraparound."},
		); err != nil {
			return nil, err
		}
	}

	// Step 24: 终端失败断言（触及重试上限）
	stepNum++ // 24
	if err := appendLoopNode("main", "loop-main-24", stepNum, schema.NodeKindAssertion,
		"Assertion FAILED: Max retry loop limit reached (5 consecutive FAILs)", "", nil, nil,
		&schema.AssertionResult{
			Command:  "go test -v ./internal/cache/...",
			ExitCode: 1,
			Passed:   false,
			Output:   "FAIL: TestRingBufferWraparoundNonPowerOfTwo failed 5 consecutive times (context bloated by 9 redundant file reads & unpruned failure stack traces).",
		}, nil,
	); err != nil {
		return nil, err
	}
	_ = eng.SetBranchStatus("main", schema.BranchStatusFailed, "Infinite test-fix loop: 5 failed mask retries + 9 redundant file reads saturated context without replacing '& (len-1)' with '% len'.")

	// ==================== 平行修复宇宙: fix/modulo-wraparound ====================
	mutLoop := &schema.MutationSpec{
		Kind:   schema.MutationPromptEdit,
		Target: "system",
		Before: "flawed mask attempt #1",
		After:  "Replace bitwise '& (len(r.buf) - 1)' with modulo '% len(r.buf)' in both Push() and Pop() to support arbitrary non-power-of-two capacities.",
		Note:   "Break infinite test loop at step 4 with explicit modulo invariant guidance",
	}
	if _, err := eng.Fork("loop-main-04", "fix/modulo-wraparound", mutLoop); err != nil {
		return nil, err
	}
	files = cloneFileMap(filesAtStep4)
	history = cloneMessages(historyAtStep4)
	treeHash = treeAtStep4

	fixedRingBuffer := strings.ReplaceAll(ringBufferV0, "& (len(r.buf) - 1)", "% len(r.buf)")
	fixedRingBuffer = strings.Replace(fixedRingBuffer, "// BUG: assumes capacity is power-of-two! Fails when cap=10 (10-1 = 9 = 0b1001)!", "// Safe modulo wraparound for arbitrary positive capacities", 1)
	fixedRingBuffer = strings.Replace(fixedRingBuffer, "// BUG: bitwise mask corrupts head index for non-power-of-two capacities!", "// Safe modulo wraparound for head pointer", 1)
	files["internal/cache/ring_buffer.go"] = fixedRingBuffer
	treeHash, err = snapshotFiles(store, files)
	if err != nil {
		return nil, err
	}

	if err := appendLoopNode("fix/modulo-wraparound", "loop-fix-05", 5, schema.NodeKindFSCheckpoint,
		"[prompt_edit] Replace bitmask with modulo '% len(r.buf)' in Push & Pop",
		"Replacing bitwise '& (len(r.buf) - 1)' with exact modulo '% len(r.buf)' in Push() and Pop() so capacity=10 wraps cleanly.",
		[]schema.ToolCall{{ID: "lf-5", Name: "write_file", Arguments: `{"path":"internal/cache/ring_buffer.go"}`}},
		&schema.MCPPayload{Method: "tools/call", ToolName: "write_file", Params: map[string]any{"path": "internal/cache/ring_buffer.go"}, Result: "wrote fixed internal/cache/ring_buffer.go", DurationMs: 11},
		nil, mutLoop,
		schema.Message{Role: "assistant", Content: "Replaced bitmask with modulo in internal/cache/ring_buffer.go."},
		schema.Message{Role: "tool", ToolCallID: "lf-5", ToolName: "write_file", Content: "path: internal/cache/ring_buffer.go\nReplaced bitmask with modulo wraparound."},
	); err != nil {
		return nil, err
	}

	passLoopOut := "=== RUN   TestRingBufferWraparoundNonPowerOfTwo\n--- PASS: TestRingBufferWraparoundNonPowerOfTwo (0.00s)\nPASS\nok  \tgithub.com/acme/telemetry-core/internal/cache\t0.032s"
	if err := appendLoopNode("fix/modulo-wraparound", "loop-fix-06", 6, schema.NodeKindAssertion,
		"Assertion PASSED: TestRingBufferWraparoundNonPowerOfTwo green in 6 steps",
		"RingBuffer wraparound passes all 3 non-power-of-two rounds cleanly!", nil,
		&schema.MCPPayload{Method: "tools/call", ToolName: "run_tests", Params: map[string]any{"package": "./internal/cache/..."}, Result: passLoopOut, DurationMs: 180},
		&schema.AssertionResult{
			Command:  "go test -v ./internal/cache/...",
			ExitCode: 0,
			Passed:   true,
			Output:   passLoopOut,
		}, nil,
	); err != nil {
		return nil, err
	}
	_ = eng.SetBranchStatus("fix/modulo-wraparound", schema.BranchStatusPassed, "Replaced bitmask with modulo '% len(r.buf)' and passed in 6 steps (eliminated 18 wasted loop steps).")

	blobs, err := store.ExportBlobs()
	if err != nil {
		return nil, err
	}
	cap.Blobs = blobs
	return cap, nil
}
