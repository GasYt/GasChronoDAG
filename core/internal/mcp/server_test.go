package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// TestMCPServerStdioEndToEndAllEightTools 通过真实 io.Pipe() 驱动完整 MCP 2025-03-26 会话，
// 端到端实测 initialize、notifications/initialized、ping、resources/list、resources/read、
// tools/list 与全部 8 个原生工具，并严格校验 stdout 零非 JSON 污染。
func TestMCPServerStdioEndToEndAllEightTools(t *testing.T) {
	srv := NewServer()

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var stderrBuf bytes.Buffer

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	doneCh := make(chan error, 1)
	go func() {
		doneCh <- srv.ServeStdio(ctx, inR, outW, &stderrBuf)
		_ = outW.Close()
	}()

	reader := bufio.NewScanner(outR)
	reader.Buffer(make([]byte, 64*1024), 8*1024*1024)

	callRPC := func(id int, method string, params any) RPCMessage {
		t.Helper()
		reqObj := map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  method,
		}
		if params != nil {
			reqObj["params"] = params
		}
		b, err := json.Marshal(reqObj)
		if err != nil {
			t.Fatalf("marshal request %s: %v", method, err)
		}
		if _, err := inW.Write(append(b, '\n')); err != nil {
			t.Fatalf("write request %s: %v", method, err)
		}
		if !reader.Scan() {
			t.Fatalf("expected JSON-RPC response line for %s (id=%d), scanner err=%v", method, id, reader.Err())
		}
		line := reader.Bytes()
		var resp RPCMessage
		if err := json.Unmarshal(line, &resp); err != nil {
			t.Fatalf("stdout emitted non-JSON line for %s: %q (%v)", method, string(line), err)
		}
		if resp.Error != nil {
			t.Fatalf("unexpected RPC error for %s: %+v", method, resp.Error)
		}
		return resp
	}

	callTool := func(id int, name string, args map[string]any) map[string]any {
		t.Helper()
		resp := callRPC(id, "tools/call", map[string]any{
			"name":      name,
			"arguments": args,
		})
		var res ToolCallResult
		if err := json.Unmarshal(resp.Result, &res); err != nil {
			t.Fatalf("unmarshal ToolCallResult for %s: %v", name, err)
		}
		if res.IsError {
			t.Fatalf("tool %s returned isError=true: %+v", name, res.Content)
		}
		if len(res.Content) == 0 || !json.Valid([]byte(res.Content[0].Text)) {
			t.Fatalf("tool %s expected valid JSON text content, got %+v", name, res.Content)
		}
		var parsed map[string]any
		if err := json.Unmarshal([]byte(res.Content[0].Text), &parsed); err != nil {
			t.Fatalf("decode tool %s JSON text: %v", name, err)
		}
		return parsed
	}

	// 1. initialize
	initResp := callRPC(1, "initialize", map[string]any{
		"protocolVersion": ProtocolVersion20250326,
		"clientInfo":      map[string]any{"name": "test-host", "version": "1.0"},
	})
	var initData map[string]any
	_ = json.Unmarshal(initResp.Result, &initData)
	if initData["protocolVersion"] != ProtocolVersion20250326 {
		t.Fatalf("unexpected protocolVersion: %v", initData["protocolVersion"])
	}

	// 2. notifications/initialized（不应产生任何 stdout 响应）
	_, _ = inW.Write([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}` + "\n"))

	// 3. ping
	_ = callRPC(2, "ping", nil)

	// 4. resources/list & resources/read
	resList := callRPC(3, "resources/list", nil)
	var rl map[string]any
	_ = json.Unmarshal(resList.Result, &rl)
	if len(rl["resources"].([]any)) < 2 {
		t.Fatalf("expected >= 2 resources, got %v", rl)
	}
	polRead := callRPC(4, "resources/read", map[string]any{"uri": "chronodag://policies"})
	if !bytes.Contains(polRead.Result, []byte("deepseek")) {
		t.Fatalf("expected deepseek policy in chronodag://policies resource, got %s", string(polRead.Result))
	}

	// 5. tools/list 验证全部 8 个原生工具已注册
	listResp := callRPC(5, "tools/list", nil)
	var tl struct {
		Tools []ToolDefinition `json:"tools"`
	}
	if err := json.Unmarshal(listResp.Result, &tl); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	if len(tl.Tools) != 8 {
		t.Fatalf("expected 8 MCP tools, got %d", len(tl.Tools))
	}

	tmpDir := t.TempDir()
	demoDir := filepath.Join(tmpDir, "capsules")

	// Tool 1: chronodag_demo
	demoOut := callTool(10, "chronodag_demo", map[string]any{"output_dir": demoDir})
	if int(demoOut["count"].(float64)) != 3 {
		t.Fatalf("chronodag_demo expected 3 capsules, got %v", demoOut)
	}
	jwtCap := filepath.Join(demoDir, "auth-jwt-regression.atrace")
	kvCap := filepath.Join(demoDir, "kv-cache-avalanche.atrace")

	// Tool 2: chronodag_inspect
	inspectOut := callTool(11, "chronodag_inspect", map[string]any{
		"capsule_path":  jwtCap,
		"include_files": true,
	})
	if inspectOut["id"] == "" || int(inspectOut["nodeCount"].(float64)) < 20 {
		t.Fatalf("unexpected chronodag_inspect output: %+v", inspectOut)
	}

	// Tool 3: chronodag_xray (using deepseek backend!)
	xrayOut := callTool(12, "chronodag_xray", map[string]any{
		"capsule_path": kvCap,
		"backend":      "deepseek",
	})
	if xrayOut["backend"] != "deepseek" || len(xrayOut["bustEvents"].([]any)) == 0 {
		t.Fatalf("unexpected chronodag_xray deepseek output: backend=%v busts=%d",
			xrayOut["backend"], len(xrayOut["bustEvents"].([]any)))
	}

	// Tool 4: chronodag_compile (O1 on deepseek)
	compileOut := callTool(13, "chronodag_compile", map[string]any{
		"capsule_path": kvCap,
		"opt_level":    "O1",
		"backend":      "deepseek",
	})
	if compileOut["backend"] != "deepseek" || compileOut["afterCacheHitRate"].(float64) <= 0.70 {
		t.Fatalf("expected high DeepSeek O1 hit rate on kv-cache-avalanche, got %v", compileOut["afterCacheHitRate"])
	}

	// Tool 5: chronodag_bisect
	bisectOut := callTool(14, "chronodag_bisect", map[string]any{
		"capsule_path": jwtCap,
	})
	if int(bisectOut["culpritStep"].(float64)) != 19 {
		t.Fatalf("expected culpritStep=19 on auth-jwt-regression, got %v", bisectOut["culpritStep"])
	}

	// Tool 6: chronodag_fork (with output_path saving new .atrace)
	forkedPath := filepath.Join(tmpDir, "forked.atrace")
	forkOut := callTool(15, "chronodag_fork", map[string]any{
		"capsule_path":  jwtCap,
		"from_node_id":  "jwt-main-19",
		"new_branch":    "mcp-fix-o2",
		"mutation_kind": "context_compile",
		"target":        "all",
		"after":         "O2",
		"output_path":   forkedPath,
	})
	if forkOut["newBranch"] != "mcp-fix-o2" {
		t.Fatalf("unexpected chronodag_fork result: %+v", forkOut)
	}
	if _, err := os.Stat(forkedPath); err != nil {
		t.Fatalf("expected forked capsule saved at %s: %v", forkedPath, err)
	}

	// Tool 7: chronodag_diff (branch diff on forked capsule)
	diffOut := callTool(16, "chronodag_diff", map[string]any{
		"capsule_path": forkedPath,
		"branch_a":     "main",
		"branch_b":     "mcp-fix-o2",
	})
	if diffOut["branchB"] != "mcp-fix-o2" {
		t.Fatalf("unexpected chronodag_diff result: %+v", diffOut)
	}

	// Tool 8: chronodag_snapshot (Merkle snapshot + directory diff)
	wsA := filepath.Join(tmpDir, "wsA")
	wsB := filepath.Join(tmpDir, "wsB")
	_ = os.MkdirAll(wsA, 0o755)
	_ = os.MkdirAll(wsB, 0o755)
	_ = os.WriteFile(filepath.Join(wsA, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wsB, "main.go"), []byte("package main\nfunc main() { println(\"v2\") }\n"), 0o644)

	snapOut := callTool(17, "chronodag_snapshot", map[string]any{
		"dir":         wsA,
		"compare_dir": wsB,
	})
	if snapOut["treeHash"] == "" || len(snapOut["diffs"].([]any)) != 1 {
		t.Fatalf("unexpected chronodag_snapshot output: %+v", snapOut)
	}

	// 优雅关闭 stdin，确保 ServeStdio 干净退出
	_ = inW.Close()
	if err := <-doneCh; err != nil {
		t.Fatalf("ServeStdio returned error on clean EOF: %v", err)
	}
}
