package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMCPStdioInterceptRecordMockAndFaultInjection(t *testing.T) {
	gw := NewGateway(GatewayConfig{
		BranchName: "main",
		Rules: []Rule{
			// 第 2 步：对 read_file 施加离线 Mock 结果（不触达上游）
			{
				Step:       2,
				Method:     "tools/call",
				ToolName:   "read_file",
				MockResult: "package auth\n// Mocked deterministic snapshot",
			},
			// 第 3 步：对 run_tests 注入 JSON-RPC 故障
			{
				Step:        3,
				Method:      "tools/call",
				ToolName:    "run_tests",
				InjectError: &RPCError{Code: -32001, Message: "injected timeout fault"},
			},
		},
	})

	// 构造客户端发出的 3 条连续 JSON-RPC 2.0 请求
	clientReqs := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"read_file","arguments":{"path":"auth/jwt.go"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"run_tests","arguments":{"pkg":"./..."}}}`,
	}, "\n") + "\n"

	// 使用管道模拟上游 MCP 进程：只应收到第 1 条未被拦截的 tools/list 请求！
	srvInR, srvInW := io.Pipe()
	srvOutR, srvOutW := io.Pipe()

	upstreamReceived := 0
	go func() {
		defer srvOutW.Close()
		sc := newLargeLineScanner(srvInR)
		for sc.Scan() {
			upstreamReceived++
			var req RPCMessage
			_ = json.Unmarshal(sc.Bytes(), &req)
			resp := RPCMessage{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  json.RawMessage(`{"tools":[{"name":"read_file"},{"name":"run_tests"}]}`),
			}
			b, _ := json.Marshal(resp)
			_, _ = srvOutW.Write(append(b, '\n'))
		}
	}()

	var clientOut bytes.Buffer
	if err := gw.InterceptStdio(context.Background(), strings.NewReader(clientReqs), &clientOut, srvInW, srvOutR); err != nil {
		t.Fatalf("InterceptStdio failed: %v", err)
	}

	if upstreamReceived != 1 {
		t.Fatalf("expected only 1 request forwarded to upstream MCP server, got %d", upstreamReceived)
	}

	outLines := strings.Split(strings.TrimSpace(clientOut.String()), "\n")
	if len(outLines) != 3 {
		t.Fatalf("expected 3 JSON-RPC responses to client, got %d: %s", len(outLines), clientOut.String())
	}

	outStr := clientOut.String()
	if !strings.Contains(outStr, "Mocked deterministic snapshot") {
		t.Fatalf("expected step 2 mock result in client output: %s", outStr)
	}
	if !strings.Contains(outStr, "injected timeout fault") {
		t.Fatalf("expected step 3 injected fault in client output: %s", outStr)
	}

	recs := gw.Records()
	if len(recs) != 3 {
		t.Fatalf("expected 3 recorded MCP payloads, got %d", len(recs))
	}
	if len(gw.Capsule().Nodes) != 3 {
		t.Fatalf("expected 3 DAG nodes recorded in capsule, got %d", len(gw.Capsule().Nodes))
	}
}

func TestMCPHTTPGatewayRecordAndFault(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req RPCMessage
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(RPCMessage{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  json.RawMessage(`{"status":"upstream-ok"}`),
		})
	}))
	defer upstream.Close()

	gw := NewGateway(GatewayConfig{
		UpstreamURL: upstream.URL,
		Rules: []Rule{
			{Step: 2, Method: "tools/call", ToolName: "deploy", InjectError: &RPCError{Code: -32099, Message: "chaos blocked"}},
		},
	})
	srv := httptest.NewServer(gw)
	defer srv.Close()

	// Step 1: 正常透传上游并录制
	r1, err := http.Post(srv.URL+"/mcp", "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":"a","method":"tools/call","params":{"name":"ping"}}`))
	if err != nil {
		t.Fatalf("HTTP MCP call 1 failed: %v", err)
	}
	b1, _ := io.ReadAll(r1.Body)
	_ = r1.Body.Close()
	if !strings.Contains(string(b1), "upstream-ok") {
		t.Fatalf("unexpected step 1 response: %s", string(b1))
	}

	// Step 2: 命中按步故障注入规则
	r2, err := http.Post(srv.URL+"/mcp", "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":"b","method":"tools/call","params":{"name":"deploy"}}`))
	if err != nil {
		t.Fatalf("HTTP MCP call 2 failed: %v", err)
	}
	b2, _ := io.ReadAll(r2.Body)
	_ = r2.Body.Close()
	if r2.Header.Get("X-ChronoDAG-MCP-Intercepted") != "true" || !strings.Contains(string(b2), "chaos blocked") {
		t.Fatalf("unexpected step 2 fault response: %s", string(b2))
	}
	if len(gw.Records()) != 2 {
		t.Fatalf("expected 2 recorded HTTP MCP payloads, got %d", len(gw.Records()))
	}
}
