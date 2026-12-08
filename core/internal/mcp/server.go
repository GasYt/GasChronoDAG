package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/chronodag/chronodag/examples/fixtures"
	"github.com/chronodag/chronodag/internal/atrace"
	"github.com/chronodag/chronodag/internal/bisect"
	"github.com/chronodag/chronodag/internal/cas"
	"github.com/chronodag/chronodag/internal/compiler"
	"github.com/chronodag/chronodag/internal/dag"
	"github.com/chronodag/chronodag/internal/kvcache"
	"github.com/chronodag/chronodag/internal/merkle"
	"github.com/chronodag/chronodag/pkg/schema"
)

const (
	// MCPServerName 为暴露给各类宿主（Antigravity / Claude Code / Codex / Cursor 等）的原生服务名。
	MCPServerName = "chronodag"
	// MCPServerVersion 为 ChronoDAG MCP 服务器版本号。
	MCPServerVersion = "0.2.0"

	// 支持的双代标准 MCP 协议版本。
	ProtocolVersion20241105 = "2024-11-05"
	ProtocolVersion20250326 = "2025-03-26"
)

// ToolDefinition 描述单个遵循 MCP 规范的工具元数据与 JSON Schema 输入契约。
type ToolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// ResourceDefinition 描述 MCP 可读静态或动态资源项。
type ResourceDefinition struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

// ToolContentItem 表示 MCP tools/call 返回内容块（text）。
type ToolContentItem struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// ToolCallResult 遵循 MCP 2024-11-05 与 2025-03-26 规范，同时返回文本 JSON 与 structuredContent。
type ToolCallResult struct {
	Content           []ToolContentItem `json:"content"`
	StructuredContent any               `json:"structuredContent,omitempty"`
	IsError           bool              `json:"isError,omitempty"`
}

// Server 实现零外部依赖、严格换行 JSON-RPC 2.0 的 ChronoDAG 原生 8 工具 MCP stdio 服务器。
type Server struct {
	mu    sync.RWMutex
	tools []ToolDefinition
}

// NewServer 初始化并注册全部 8 个 ChronoDAG 原生 MCP 工具。
func NewServer() *Server {
	s := &Server{}
	s.tools = buildBuiltinToolDefinitions()
	return s
}

// Tools 返回已注册的 MCP 工具定义列表副本。
func (s *Server) Tools() []ToolDefinition {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ToolDefinition, len(s.tools))
	copy(out, s.tools)
	return out
}

// ServeStdio 启动标准换行分隔 JSON-RPC 2.0 MCP stdio 事件循环。
// 严格约束：stdout 仅写入合法单行 JSON-RPC 响应，一切运行与诊断日志仅写入 stderr（若非 nil）。
func (s *Server) ServeStdio(ctx context.Context, stdin io.Reader, stdout io.Writer, stderr io.Writer) error {
	if stdin == nil || stdout == nil {
		return fmt.Errorf("mcp server: stdin and stdout must be non-nil")
	}
	var writeMu sync.Mutex
	writeJSONLine := func(resp *RPCMessage) error {
		b, err := json.Marshal(resp)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		if _, err := stdout.Write(append(b, '\n')); err != nil {
			return err
		}
		return nil
	}

	logStderr := func(format string, args ...any) {
		if stderr != nil {
			_, _ = fmt.Fprintf(stderr, "[chronodag-mcp] "+format+"\n", args...)
		}
	}

	scanner := newLargeLineScanner(stdin)
	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		raw := bytes.TrimSpace(scanner.Bytes())
		if len(raw) == 0 {
			continue
		}

		var req RPCMessage
		if err := json.Unmarshal(raw, &req); err != nil {
			logStderr("parse error: %v", err)
			errResp := &RPCMessage{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &RPCError{Code: -32700, Message: fmt.Sprintf("Parse error: %v", err)},
			}
			if wErr := writeJSONLine(errResp); wErr != nil {
				return wErr
			}
			continue
		}

		resp := s.HandleMessage(&req, logStderr)
		// JSON-RPC 2.0 通知（无 id，如 notifications/initialized）不回发任何响应
		if resp == nil {
			continue
		}
		if err := writeJSONLine(resp); err != nil {
			return err
		}
	}

	if err := scanner.Err(); err != nil && err != io.EOF {
		return err
	}
	return nil
}

// HandleMessage 同步分发单条 MCP JSON-RPC 2.0 请求并返回响应（通知消息返回 nil）。
func (s *Server) HandleMessage(req *RPCMessage, logFn func(string, ...any)) *RPCMessage {
	if req == nil {
		return nil
	}
	// 所有 notifications/* 均按 JSON-RPC 2.0 通知语义静默确认
	if strings.HasPrefix(req.Method, "notifications/") || len(bytes.TrimSpace(req.ID)) == 0 {
		if logFn != nil && req.Method != "" {
			logFn("received notification: %s", req.Method)
		}
		return nil
	}

	switch req.Method {
	case "initialize":
		return s.handleInitialize(req)
	case "ping":
		return okResponse(req.ID, map[string]any{})
	case "tools/list":
		return okResponse(req.ID, map[string]any{
			"tools": s.Tools(),
		})
	case "tools/call":
		return s.handleToolsCall(req, logFn)
	case "resources/list":
		return okResponse(req.ID, map[string]any{
			"resources": builtinResources(),
		})
	case "resources/read":
		return s.handleResourcesRead(req)
	default:
		return errResponse(req.ID, -32601, fmt.Sprintf("Method not found: %s", req.Method))
	}
}

func (s *Server) handleInitialize(req *RPCMessage) *RPCMessage {
	var params struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if len(req.Params) > 0 {
		_ = json.Unmarshal(req.Params, &params)
	}
	negotiated := ProtocolVersion20250326
	if params.ProtocolVersion == ProtocolVersion20241105 || params.ProtocolVersion == ProtocolVersion20250326 {
		negotiated = params.ProtocolVersion
	}
	return okResponse(req.ID, map[string]any{
		"protocolVersion": negotiated,
		"capabilities": map[string]any{
			"tools": map[string]any{
				"listChanged": false,
			},
			"resources": map[string]any{
				"subscribe":   false,
				"listChanged": false,
			},
		},
		"serverInfo": map[string]any{
			"name":    MCPServerName,
			"version": MCPServerVersion,
		},
		"instructions": "ChronoDAG MCP Server: analyze KV-Cache prefix busts across anthropic/openai/gemini/deepseek/vllm, run ContextCC (O0-O3) compilation, pinpoint causal regressions with two-stage bisect, fork counterfactual universes, inspect .atrace capsules, and compute Merkle workspace snapshots/diffs.",
	})
}

func (s *Server) handleToolsCall(req *RPCMessage, logFn func(string, ...any)) *RPCMessage {
	var params struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if len(req.Params) == 0 {
		return errResponse(req.ID, -32602, "Invalid params: missing tools/call parameters")
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return errResponse(req.ID, -32602, fmt.Sprintf("Invalid params: %v", err))
	}
	if params.Arguments == nil {
		params.Arguments = make(map[string]any)
	}

	var (
		data any
		err  error
	)

	switch params.Name {
	case "chronodag_xray":
		data, err = s.toolXRay(params.Arguments)
	case "chronodag_compile":
		data, err = s.toolCompile(params.Arguments)
	case "chronodag_bisect":
		data, err = s.toolBisect(params.Arguments)
	case "chronodag_fork":
		data, err = s.toolFork(params.Arguments)
	case "chronodag_diff":
		data, err = s.toolDiff(params.Arguments)
	case "chronodag_inspect":
		data, err = s.toolInspect(params.Arguments)
	case "chronodag_snapshot":
		data, err = s.toolSnapshot(params.Arguments)
	case "chronodag_demo":
		data, err = s.toolDemo(params.Arguments)
	default:
		return errResponse(req.ID, -32601, fmt.Sprintf("Unknown tool: %s", params.Name))
	}

	if err != nil {
		if logFn != nil {
			logFn("tool %s error: %v", params.Name, err)
		}
		return okResponse(req.ID, ToolCallResult{
			Content: []ToolContentItem{{
				Type: "text",
				Text: fmt.Sprintf("Error executing %s: %v", params.Name, err),
			}},
			IsError: true,
		})
	}

	pretty, mErr := json.MarshalIndent(data, "", "  ")
	if mErr != nil {
		return errResponse(req.ID, -32603, fmt.Sprintf("Failed marshaling tool result: %v", mErr))
	}
	return okResponse(req.ID, ToolCallResult{
		Content: []ToolContentItem{{
			Type: "text",
			Text: string(pretty),
		}},
		StructuredContent: data,
		IsError:           false,
	})
}

func (s *Server) handleResourcesRead(req *RPCMessage) *RPCMessage {
	var params struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil || strings.TrimSpace(params.URI) == "" {
		return errResponse(req.ID, -32602, "Invalid params: uri is required")
	}
	uri := strings.TrimSpace(params.URI)

	switch {
	case uri == "chronodag://policies":
		raw, _ := json.MarshalIndent(kvcache.AllPolicies(), "", "  ")
		return okResponse(req.ID, map[string]any{
			"contents": []map[string]any{{
				"uri":      uri,
				"mimeType": "application/json",
				"text":     string(raw),
			}},
		})

	case uri == "chronodag://capsules/catalog":
		specs := fixtures.AllSpecs()
		catalog := make([]map[string]string, 0, len(specs))
		for _, sp := range specs {
			catalog = append(catalog, map[string]string{
				"filename": sp.Filename,
				"uri":      "chronodag://demo/" + sp.Filename,
			})
		}
		raw, _ := json.MarshalIndent(catalog, "", "  ")
		return okResponse(req.ID, map[string]any{
			"contents": []map[string]any{{
				"uri":      uri,
				"mimeType": "application/json",
				"text":     string(raw),
			}},
		})

	case strings.HasPrefix(uri, "chronodag://capsule"):
		parsed, err := url.Parse(uri)
		if err != nil {
			return errResponse(req.ID, -32602, fmt.Sprintf("Invalid capsule resource URI: %v", err))
		}
		capPath := parsed.Query().Get("path")
		if capPath == "" {
			return errResponse(req.ID, -32602, "chronodag://capsule requires ?path=<file.atrace>")
		}
		info, err := s.toolInspect(map[string]any{"capsule_path": capPath})
		if err != nil {
			return errResponse(req.ID, -32002, err.Error())
		}
		raw, _ := json.MarshalIndent(info, "", "  ")
		return okResponse(req.ID, map[string]any{
			"contents": []map[string]any{{
				"uri":      uri,
				"mimeType": "application/json",
				"text":     string(raw),
			}},
		})

	default:
		return errResponse(req.ID, -32002, fmt.Sprintf("Resource not found: %s", uri))
	}
}

// --- 8 个原生 ChronoDAG MCP 工具实现 ---

func (s *Server) toolXRay(args map[string]any) (any, error) {
	capPath := argStr(args, "capsule_path", "capsulePath", "capsule", "path")
	if capPath == "" {
		return nil, fmt.Errorf("capsule_path is required")
	}
	branch := argStr(args, "branch")
	backend := argStr(args, "backend", "provider")
	if backend == "" {
		backend = schema.ProviderAnthropic
	}

	capObj, err := atrace.LoadFile(capPath)
	if err != nil {
		return nil, err
	}
	return kvcache.AnalyzeBranch(capObj, branch, backend)
}

func (s *Server) toolCompile(args map[string]any) (any, error) {
	capPath := argStr(args, "capsule_path", "capsulePath", "capsule", "path")
	if capPath == "" {
		return nil, fmt.Errorf("capsule_path is required")
	}
	branch := argStr(args, "branch")
	optLevel := argStr(args, "opt_level", "optLevel", "opt")
	if optLevel == "" {
		optLevel = compiler.OptLevelO2
	}
	backend := argStr(args, "backend", "provider")
	if backend == "" {
		backend = schema.ProviderAnthropic
	}

	capObj, err := atrace.LoadFile(capPath)
	if err != nil {
		return nil, err
	}
	return compiler.CompileBranch(capObj, branch, optLevel, backend)
}

func (s *Server) toolBisect(args map[string]any) (any, error) {
	capPath := argStr(args, "capsule_path", "capsulePath", "capsule", "path")
	if capPath == "" {
		return nil, fmt.Errorf("capsule_path is required")
	}
	branch := argStr(args, "branch", "failed_branch", "failedBranch")

	capObj, err := atrace.LoadFile(capPath)
	if err != nil {
		return nil, err
	}
	return bisect.Run(capObj, branch, nil)
}

func (s *Server) toolFork(args map[string]any) (any, error) {
	capPath := argStr(args, "capsule_path", "capsulePath", "capsule", "path")
	fromNode := argStr(args, "from_node_id", "fromNodeID", "from_node", "from")
	newBranch := argStr(args, "new_branch", "newBranch", "branch")
	if capPath == "" || fromNode == "" || newBranch == "" {
		return nil, fmt.Errorf("capsule_path, from_node_id, and new_branch are required")
	}

	capObj, err := atrace.LoadFile(capPath)
	if err != nil {
		return nil, err
	}
	eng, err := dag.NewEngine(capObj)
	if err != nil {
		return nil, err
	}

	mutKind := argStr(args, "mutation_kind", "mutationKind", "kind")
	mutTarget := argStr(args, "target")
	mutBefore := argStr(args, "before")
	mutAfter := argStr(args, "after")
	mutNote := argStr(args, "note")
	var mut *schema.MutationSpec
	if mutKind != "" || mutAfter != "" || mutTarget != "" {
		if mutKind == "" {
			mutKind = schema.MutationPromptEdit
		}
		mut = &schema.MutationSpec{
			Kind:   mutKind,
			Target: mutTarget,
			Before: mutBefore,
			After:  mutAfter,
			Note:   mutNote,
		}
	}

	br, created, err := eng.ForkWithCounterfactual(fromNode, newBranch, mut)
	if err != nil {
		return nil, err
	}

	// 若指定 context_compile 反事实变异，对新分支 LLM 节点应用真实 ContextCC 编译
	if mut != nil && mut.Kind == schema.MutationContextCompile {
		opt := mut.After
		if opt == "" {
			opt = compiler.OptLevelO2
		}
		for _, cn := range created {
			if live, ok := capObj.Nodes[cn.ID]; ok && live != nil && live.LLM != nil {
				if compiledSnap, _, _, _ := compiler.CompileSnapshot(live.LLM, live.Step, opt); compiledSnap != nil {
					live.LLM = compiledSnap
					live.LLM.InputTokens = kvcache.CountTokens(kvcache.SerializeSnapshot(compiledSnap).RawText)
				}
			}
		}
	}

	outputPath := argStr(args, "output_path", "outputPath", "out")
	if outputPath != "" {
		if err := atrace.SaveFile(outputPath, capObj); err != nil {
			return nil, fmt.Errorf("failed saving forked capsule to %q: %w", outputPath, err)
		}
	}

	createdIDs := make([]string, 0, len(created))
	for _, n := range created {
		createdIDs = append(createdIDs, n.ID)
	}

	return map[string]any{
		"capsuleID":        capObj.ID,
		"fromNodeID":       fromNode,
		"newBranch":        newBranch,
		"branch":           br,
		"createdNodeCount": len(created),
		"createdNodeIDs":   createdIDs,
		"outputPath":       outputPath,
	}, nil
}

func (s *Server) toolDiff(args map[string]any) (any, error) {
	capPath := argStr(args, "capsule_path", "capsulePath", "capsule", "path")
	if capPath == "" {
		return nil, fmt.Errorf("capsule_path is required")
	}

	capObj, err := atrace.LoadFile(capPath)
	if err != nil {
		return nil, err
	}
	store, err := cas.NewMemoryStoreFromBlobs(capObj.Blobs, false)
	if err != nil {
		return nil, err
	}

	nodeA := argStr(args, "node_a", "nodeA")
	nodeB := argStr(args, "node_b", "nodeB")
	if nodeA != "" || nodeB != "" {
		var hashA, hashB string
		if nodeA != "" && nodeA != "empty" {
			na, ok := capObj.Nodes[nodeA]
			if !ok || na == nil {
				return nil, fmt.Errorf("node_a %q not found", nodeA)
			}
			hashA = na.FSTreeHash
		}
		if nodeB != "" && nodeB != "empty" {
			nb, ok := capObj.Nodes[nodeB]
			if !ok || nb == nil {
				return nil, fmt.Errorf("node_b %q not found", nodeB)
			}
			hashB = nb.FSTreeHash
		}
		diffs, err := merkle.DiffTrees(store, hashA, hashB)
		if err != nil {
			return nil, err
		}
		if diffs == nil {
			diffs = []schema.FSDiffEntry{}
		}
		return map[string]any{
			"mode":    "nodes",
			"nodeA":   nodeA,
			"nodeB":   nodeB,
			"fsDiffs": diffs,
		}, nil
	}

	branchA := argStr(args, "branch_a", "branchA", "from")
	branchB := argStr(args, "branch_b", "branchB", "to")
	if branchA == "" {
		branchA = capObj.DefaultBranch
	}
	if branchB == "" {
		names := make([]string, 0, len(capObj.Branches))
		for k := range capObj.Branches {
			if k != branchA {
				names = append(names, k)
			}
		}
		sort.Strings(names)
		if len(names) > 0 {
			branchB = names[0]
		} else {
			branchB = branchA
		}
	}

	return dag.ComputeBranchDiff(capObj, store, branchA, branchB)
}

func (s *Server) toolInspect(args map[string]any) (any, error) {
	capPath := argStr(args, "capsule_path", "capsulePath", "capsule", "path")
	if capPath == "" {
		return nil, fmt.Errorf("capsule_path is required")
	}
	branch := argStr(args, "branch")
	nodeID := argStr(args, "node_id", "nodeID")
	includeFiles := argBool(args, "include_files", "includeFiles")

	capObj, err := atrace.LoadFile(capPath)
	if err != nil {
		return nil, err
	}
	if branch == "" {
		branch = capObj.DefaultBranch
	}

	branchNames := make([]string, 0, len(capObj.Branches))
	for name := range capObj.Branches {
		branchNames = append(branchNames, name)
	}
	sort.Strings(branchNames)

	eng, err := dag.NewEngine(capObj)
	if err != nil {
		return nil, err
	}
	timeline, _ := eng.Timeline(branch)
	stepSummaries := make([]map[string]any, 0, len(timeline))
	for _, n := range timeline {
		entry := map[string]any{
			"id":         n.ID,
			"step":       n.Step,
			"kind":       n.Kind,
			"label":      n.Label,
			"fsTreeHash": n.FSTreeHash,
		}
		if n.LLM != nil {
			entry["provider"] = n.LLM.Provider
			entry["model"] = n.LLM.Model
			entry["inputTokens"] = n.LLM.InputTokens
			entry["costUSD"] = n.LLM.CostUSD
		}
		if n.Assertion != nil {
			entry["assertionPassed"] = n.Assertion.Passed
		}
		stepSummaries = append(stepSummaries, entry)
	}

	out := map[string]any{
		"id":            capObj.ID,
		"name":          capObj.Name,
		"description":   capObj.Description,
		"version":       capObj.Version,
		"createdAt":     capObj.CreatedAt,
		"rootNodeID":    capObj.RootNodeID,
		"defaultBranch": capObj.DefaultBranch,
		"branchNames":   branchNames,
		"branches":      capObj.Branches,
		"nodeCount":     len(capObj.Nodes),
		"blobCount":     len(capObj.Blobs),
		"totalCostUSD":  capObj.TotalCostUSD(),
		"timeline":      stepSummaries,
	}

	if nodeID != "" {
		n, ok := capObj.Nodes[nodeID]
		if !ok || n == nil {
			return nil, fmt.Errorf("node_id %q not found in capsule %q", nodeID, capObj.ID)
		}
		out["node"] = n
		if includeFiles && n.FSTreeHash != "" {
			if store, err := cas.NewMemoryStoreFromBlobs(capObj.Blobs, false); err == nil {
				if files, err := merkle.FlattenFiles(store, n.FSTreeHash); err == nil {
					out["files"] = files
				}
			}
		}
	} else if includeFiles {
		if br, ok := capObj.Branches[branch]; ok && br != nil {
			if head := capObj.Nodes[br.HeadNodeID]; head != nil && head.FSTreeHash != "" {
				if store, err := cas.NewMemoryStoreFromBlobs(capObj.Blobs, false); err == nil {
					if files, err := merkle.FlattenFiles(store, head.FSTreeHash); err == nil {
						out["files"] = files
					}
				}
			}
		}
	}

	return out, nil
}

func (s *Server) toolSnapshot(args map[string]any) (any, error) {
	dir := argStr(args, "dir", "workspace", "path")
	if dir == "" {
		return nil, fmt.Errorf("dir is required")
	}
	compareDir := argStr(args, "compare_dir", "compareDir", "compare_workspace")
	includeFiles := true
	if _, exists := args["include_files"]; exists {
		includeFiles = argBool(args, "include_files")
	} else if _, exists := args["includeFiles"]; exists {
		includeFiles = argBool(args, "includeFiles")
	}

	store := cas.NewMemoryStore(false)
	hashA, err := merkle.SnapshotDir(store, dir)
	if err != nil {
		return nil, err
	}
	filesA, err := merkle.FlattenFiles(store, hashA)
	if err != nil {
		return nil, err
	}
	var totalBytes int64
	for _, f := range filesA {
		totalBytes += f.Size
	}

	res := map[string]any{
		"dir":        filepath.Clean(dir),
		"treeHash":   hashA,
		"fileCount":  len(filesA),
		"totalBytes": totalBytes,
	}
	if includeFiles {
		res["files"] = filesA
	}

	if compareDir != "" {
		hashB, err := merkle.SnapshotDir(store, compareDir)
		if err != nil {
			return nil, fmt.Errorf("compare_dir snapshot failed: %w", err)
		}
		diffs, err := merkle.DiffTrees(store, hashA, hashB)
		if err != nil {
			return nil, fmt.Errorf("merkle diff failed: %w", err)
		}
		if diffs == nil {
			diffs = []schema.FSDiffEntry{}
		}
		res["compareDir"] = filepath.Clean(compareDir)
		res["compareTreeHash"] = hashB
		res["diffs"] = diffs
	}

	return res, nil
}

func (s *Server) toolDemo(args map[string]any) (any, error) {
	outDir := argStr(args, "output_dir", "outputDir", "dir", "out")
	if outDir == "" {
		return nil, fmt.Errorf("output_dir is required")
	}
	written, err := fixtures.GenerateAll(outDir)
	if err != nil {
		return nil, err
	}

	items := make([]map[string]any, 0, len(written))
	for _, p := range written {
		var sz int64
		if fi, statErr := os.Stat(p); statErr == nil {
			sz = fi.Size()
		}
		items = append(items, map[string]any{
			"filename":  filepath.Base(p),
			"path":      p,
			"sizeBytes": sz,
		})
	}
	return map[string]any{
		"outputDir": filepath.Clean(outDir),
		"count":     len(items),
		"files":     items,
	}, nil
}

// --- 工具 Schema 与资源清单定义 ---

func buildBuiltinToolDefinitions() []ToolDefinition {
	backendsEnum := []string{
		schema.ProviderAnthropic,
		schema.ProviderOpenAI,
		schema.ProviderGemini,
		schema.ProviderDeepSeek,
		schema.ProviderVLLM,
	}
	return []ToolDefinition{
		{
			Name:        "chronodag_xray",
			Description: "Run byte-level KV-Cache Radix Prefix Tree analysis on an .atrace capsule branch across anthropic, openai, gemini, deepseek, or vllm caching policies.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"capsule_path": map[string]any{"type": "string", "description": "Path to a .atrace execution capsule file"},
					"branch":       map[string]any{"type": "string", "description": "Target branch name (defaults to capsule defaultBranch)"},
					"backend":      map[string]any{"type": "string", "enum": backendsEnum, "default": "anthropic", "description": "KV-Cache inference backend policy"},
				},
				"required": []string{"capsule_path"},
			},
		},
		{
			Name:        "chronodag_compile",
			Description: "Run ContextCC (O0/O1/O2/O3) context compilation on an .atrace capsule branch, returning before/after tokens, KV hit rate, USD cost savings, TTFT speedup, diffs, and IR Def-Use graph.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"capsule_path": map[string]any{"type": "string", "description": "Path to a .atrace execution capsule file"},
					"branch":       map[string]any{"type": "string", "description": "Target branch name"},
					"opt_level":    map[string]any{"type": "string", "enum": []string{"O0", "O1", "O2", "O3"}, "default": "O2", "description": "ContextCC optimization level"},
					"backend":      map[string]any{"type": "string", "enum": backendsEnum, "default": "anthropic", "description": "KV-Cache inference backend policy"},
				},
				"required": []string{"capsule_path"},
			},
		},
		{
			Name:        "chronodag_bisect",
			Description: "Run two-stage causal bisect (Temporal Binary Search + Zeller ddmin Context Delta Debugging + CRS ranking) to pinpoint the exact regression step and minimal poison context blocks.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"capsule_path": map[string]any{"type": "string", "description": "Path to a .atrace execution capsule file"},
					"branch":       map[string]any{"type": "string", "description": "Failed branch name (auto-detects first failed branch if omitted)"},
				},
				"required": []string{"capsule_path"},
			},
		},
		{
			Name:        "chronodag_fork",
			Description: "Fork a counterfactual parallel universe branch from any historical execution node with an optional mutation (prompt_edit, tool_override, model_switch, context_compile) and optionally save the updated .atrace file.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"capsule_path":  map[string]any{"type": "string", "description": "Path to source .atrace capsule file"},
					"from_node_id":  map[string]any{"type": "string", "description": "Historical node ID to fork from"},
					"new_branch":    map[string]any{"type": "string", "description": "Name of the new counterfactual branch"},
					"mutation_kind": map[string]any{"type": "string", "enum": []string{"prompt_edit", "tool_override", "model_switch", "context_compile"}, "description": "Type of counterfactual mutation"},
					"target":        map[string]any{"type": "string", "description": "Mutation target (e.g. system, tool name, or all)"},
					"before":        map[string]any{"type": "string", "description": "Optional substring to replace"},
					"after":         map[string]any{"type": "string", "description": "Replacement value or opt level (e.g. O2)"},
					"note":          map[string]any{"type": "string", "description": "Human-readable mutation note"},
					"output_path":   map[string]any{"type": "string", "description": "Optional path to write the updated .atrace capsule"},
				},
				"required": []string{"capsule_path", "from_node_id", "new_branch"},
			},
		},
		{
			Name:        "chronodag_diff",
			Description: "Compute either a full parallel-universe branch diff (branch_a vs branch_b) or a Merkle filesystem Unified Diff between two execution nodes (node_a vs node_b).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"capsule_path": map[string]any{"type": "string", "description": "Path to a .atrace execution capsule file"},
					"branch_a":     map[string]any{"type": "string", "description": "Baseline branch name for branch diff"},
					"branch_b":     map[string]any{"type": "string", "description": "Comparison branch name for branch diff"},
					"node_a":       map[string]any{"type": "string", "description": "Baseline node ID for Merkle FS diff"},
					"node_b":       map[string]any{"type": "string", "description": "Target node ID for Merkle FS diff"},
				},
				"required": []string{"capsule_path"},
			},
		},
		{
			Name:        "chronodag_inspect",
			Description: "Inspect an .atrace capsule's metadata, branches, timeline summary, specific node payload, and optional Merkle file listing.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"capsule_path":  map[string]any{"type": "string", "description": "Path to a .atrace execution capsule file"},
					"branch":        map[string]any{"type": "string", "description": "Branch name to inspect timeline"},
					"node_id":       map[string]any{"type": "string", "description": "Optional specific node ID to inspect in full detail"},
					"include_files": map[string]any{"type": "boolean", "default": false, "description": "Include flattened Merkle file list"},
				},
				"required": []string{"capsule_path"},
			},
		},
		{
			Name:        "chronodag_snapshot",
			Description: "Compute a deterministic SHA-256 Merkle directory snapshot of a workspace directory, and optionally diff it against a second directory.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"dir":           map[string]any{"type": "string", "description": "Workspace directory path to snapshot"},
					"compare_dir":   map[string]any{"type": "string", "description": "Optional second directory to compute Unified Diff against dir"},
					"include_files": map[string]any{"type": "boolean", "default": true, "description": "Include flattened file inventory in result"},
				},
				"required": []string{"dir"},
			},
		},
		{
			Name:        "chronodag_demo",
			Description: "Generate all three official ChronoDAG engineering incident .atrace capsules (auth-jwt-regression, kv-cache-avalanche, infinite-test-loop) into output_dir.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"output_dir": map[string]any{"type": "string", "description": "Destination directory for generated .atrace files"},
				},
				"required": []string{"output_dir"},
			},
		},
	}
}

func builtinResources() []ResourceDefinition {
	return []ResourceDefinition{
		{
			URI:         "chronodag://policies",
			Name:        "KV-Cache Backend Policies",
			Description: "Block alignment, minimum prefix thresholds, pricing, and prefill throughput parameters for anthropic, openai, gemini, deepseek, and vllm.",
			MimeType:    "application/json",
		},
		{
			URI:         "chronodag://capsules/catalog",
			Name:        "Official Demo Capsule Catalog",
			Description: "Built-in engineering incident capsules generated by chronodag_demo.",
			MimeType:    "application/json",
		},
	}
}

func okResponse(id json.RawMessage, result any) *RPCMessage {
	raw, _ := json.Marshal(result)
	return &RPCMessage{
		JSONRPC: "2.0",
		ID:      id,
		Result:  raw,
	}
}

func errResponse(id json.RawMessage, code int, msg string) *RPCMessage {
	return &RPCMessage{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &RPCError{Code: code, Message: msg},
	}
}

func argStr(args map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := args[k]; ok {
			if s, okStr := v.(string); okStr && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func argBool(args map[string]any, keys ...string) bool {
	for _, k := range keys {
		if v, ok := args[k]; ok {
			if b, okBool := v.(bool); okBool {
				return b
			}
		}
	}
	return false
}
