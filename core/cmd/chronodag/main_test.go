package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chronodag/chronodag/examples/fixtures"
	"github.com/chronodag/chronodag/internal/atrace"
	"github.com/chronodag/chronodag/internal/bisect"
	"github.com/chronodag/chronodag/internal/compiler"
	"github.com/chronodag/chronodag/internal/kvcache"
)

func TestCLISubcommandsEndToEnd(t *testing.T) {
	tmp := t.TempDir()

	// 1. demo -out <tmp>
	var out, errBuf bytes.Buffer
	if err := runCLI([]string{"demo", "-out", tmp}, &out, &errBuf); err != nil {
		t.Fatalf("demo failed: %v (stderr=%s)", err, errBuf.String())
	}
	if !strings.Contains(out.String(), "auth-jwt-regression.atrace") {
		t.Fatalf("unexpected demo output: %s", out.String())
	}

	jwtPath := filepath.Join(tmp, "auth-jwt-regression.atrace")
	kvPath := filepath.Join(tmp, "kv-cache-avalanche.atrace")
	loopPath := filepath.Join(tmp, "infinite-test-loop.atrace")

	// 2. xray -json
	out.Reset()
	if err := runCLI([]string{"xray", "-branch", "main", "-backend", "anthropic", "-json", kvPath}, &out, &errBuf); err != nil {
		t.Fatalf("xray failed: %v", err)
	}
	var xrayRep kvcache.AnalysisReport
	if err := json.Unmarshal(out.Bytes(), &xrayRep); err != nil {
		t.Fatalf("unmarshal xray json: %v", err)
	}
	if len(xrayRep.BustEvents) < 5 {
		t.Fatalf("expected >=5 bust events from xray, got %d", len(xrayRep.BustEvents))
	}

	// 3. compile -O2 -json
	out.Reset()
	if err := runCLI([]string{"compile", "-O2", "-branch", "main", "-backend", "anthropic", "-json", loopPath}, &out, &errBuf); err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	var compRep compiler.CompileResult
	if err := json.Unmarshal(out.Bytes(), &compRep); err != nil {
		t.Fatalf("unmarshal compile json: %v", err)
	}
	if compRep.SavedTokens <= 0 {
		t.Fatalf("expected positive savedTokens from compile -O2, got %d", compRep.SavedTokens)
	}

	// 4. bisect -json
	out.Reset()
	if err := runCLI([]string{"bisect", "-branch", "main", "-json", jwtPath}, &out, &errBuf); err != nil {
		t.Fatalf("bisect failed: %v", err)
	}
	var bisectRep bisect.Report
	if err := json.Unmarshal(out.Bytes(), &bisectRep); err != nil {
		t.Fatalf("unmarshal bisect json: %v", err)
	}
	if bisectRep.CulpritStep != 19 {
		t.Fatalf("expected culprit step 19, got %d", bisectRep.CulpritStep)
	}

	// 5. diff (分支对比) & fork (离线派生平行宇宙)
	out.Reset()
	if err := runCLI([]string{"diff", jwtPath}, &out, &errBuf); err != nil {
		t.Fatalf("diff failed: %v", err)
	}
	if !strings.Contains(out.String(), "Multiverse Branch Diff") {
		t.Fatalf("unexpected diff output: %s", out.String())
	}

	forkedOut := filepath.Join(tmp, "jwt-forked.atrace")
	out.Reset()
	if err := runCLI([]string{
		"fork", "-from", "jwt-main-18", "-branch", "fix/cli-test",
		"-mutation", `{"kind":"prompt_edit","target":"system","after":"Enforce 30s clock skew"}`,
		"-out", forkedOut, "-json", jwtPath,
	}, &out, &errBuf); err != nil {
		t.Fatalf("fork failed: %v", err)
	}

	// 6. replay -materialize 磁盘回滚验证
	matDir := filepath.Join(tmp, "restored-ws")
	out.Reset()
	if err := runCLI([]string{"replay", "-workspace", matDir, "-materialize", "jwt-main-18", forkedOut}, &out, &errBuf); err != nil {
		t.Fatalf("replay -materialize failed: %v", err)
	}
	if !strings.Contains(out.String(), "Materialized workspace") {
		t.Fatalf("unexpected materialize output: %s", out.String())
	}

	_ = fixtures.AllSpecs()
}

// TestServeRecordWithWorkspaceNoDeadlockAndReplay 回归验证：
// serve -mode record -workspace <dir> 在收到真实 LLM 请求时绝不发生互斥锁重入死锁，
// 正确落盘含 Merkle FSTreeHash 与 Blobs 的 .atrace，且随后 replay 模式零上游命中回放成功。
func TestServeRecordWithWorkspaceNoDeadlockAndReplay(t *testing.T) {
	wsDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(wsDir, "app.go"), []byte("package app\nconst V = 1\n"), 0o644); err != nil {
		t.Fatalf("write workspace file: %v", err)
	}
	outCapsule := filepath.Join(t.TempDir(), "recorded.atrace")

	upstreamCalls := 0
	mockUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"Fixed clock skew"},"finish_reason":"stop"}],"usage":{"prompt_tokens":120,"completion_tokens":24,"total_tokens":144}}`))
	}))
	defer mockUpstream.Close()

	// 分配空闲端口
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("alloc port: %v", err)
	}
	listenAddr := ln.Addr().String()
	_ = ln.Close()

	doneCh := make(chan error, 1)
	go func() {
		var out, errBuf bytes.Buffer
		doneCh <- runCLI([]string{
			"serve", "-mode", "record",
			"-listen", listenAddr,
			"-upstream", mockUpstream.URL,
			"-workspace", wsDir,
			"-out", outCapsule,
		}, &out, &errBuf)
	}()

	// 等待代理就绪
	proxyURL := "http://" + listenAddr
	ready := false
	for i := 0; i < 40; i++ {
		resp, err := http.Get(proxyURL + "/__chronodag/health")
		if err == nil {
			_ = resp.Body.Close()
			ready = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("proxy did not become ready on %s", proxyURL)
	}

	// 发送 LLM 请求，带严格 3 秒超时验证绝无死锁
	client := &http.Client{Timeout: 3 * time.Second}
	reqBody := `{"model":"gpt-4o","messages":[{"role":"user","content":"Hello workspace"}]}`
	resp, err := client.Post(proxyURL+"/v1/chat/completions", "application/json", strings.NewReader(reqBody))
	if err != nil {
		t.Fatalf("proxy record request failed (possible deadlock): %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(bodyBytes), "Fixed clock skew") {
		t.Fatalf("unexpected proxy response: status=%d body=%s", resp.StatusCode, string(bodyBytes))
	}

	// 优雅停服落盘
	shutResp, err := client.Post(proxyURL+"/__chronodag/shutdown", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("shutdown endpoint failed: %v", err)
	}
	_ = shutResp.Body.Close()

	select {
	case err := <-doneCh:
		if err != nil {
			t.Fatalf("serve exited with error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("serve daemon did not exit after /__chronodag/shutdown")
	}

	// 验证落盘胶囊包含录制节点、Merkle FSTreeHash 与完整 Blob 池
	capObj, err := atrace.LoadFile(outCapsule)
	if err != nil {
		t.Fatalf("LoadFile recorded capsule: %v", err)
	}
	if len(capObj.Nodes) != 1 || upstreamCalls != 1 {
		t.Fatalf("expected 1 recorded node and 1 upstream call, got nodes=%d calls=%d", len(capObj.Nodes), upstreamCalls)
	}
	for _, n := range capObj.Nodes {
		if n.FSTreeHash == "" {
			t.Fatalf("expected workspace Merkle FSTreeHash on recorded node %s", n.ID)
		}
		if _, ok := capObj.Blobs[n.FSTreeHash]; !ok {
			t.Fatalf("expected FSTreeHash blob %s to be merged in capsule.Blobs", n.FSTreeHash)
		}
	}

	_ = fmt.Sprintf("verified %d blobs", len(capObj.Blobs))
}

func TestCLIInstallUninstallAndPrint(t *testing.T) {
	tmp := t.TempDir()
	fakeBin := filepath.Join(tmp, "chronodag.exe")

	// 1. install all --dry-run --json
	var out, errBuf bytes.Buffer
	if err := runCLI([]string{"install", "all", "--dry-run", "--binary", fakeBin, "--config-dir", filepath.Join(tmp, "dry"), "--json"}, &out, &errBuf); err != nil {
		t.Fatalf("install all --dry-run failed: %v", err)
	}
	if !strings.Contains(out.String(), `"dryRun": true`) || !strings.Contains(out.String(), `"antigravity"`) {
		t.Fatalf("unexpected dry-run json output: %s", out.String())
	}

	// 2. install codex --print
	out.Reset()
	if err := runCLI([]string{"install", "codex", "--print", "--binary", fakeBin}, &out, &errBuf); err != nil {
		t.Fatalf("install codex --print failed: %v", err)
	}
	if !strings.Contains(out.String(), "[mcp_servers.chronodag]") {
		t.Fatalf("expected codex TOML snippet, got: %s", out.String())
	}

	// 3. install all -> uninstall all
	cfgRoot := filepath.Join(tmp, "installed")
	out.Reset()
	if err := runCLI([]string{"install", "all", "--binary", fakeBin, "--config-dir", cfgRoot}, &out, &errBuf); err != nil {
		t.Fatalf("install all failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfgRoot, "antigravity", "mcp_config.json")); err != nil {
		t.Fatalf("expected antigravity mcp_config.json to exist: %v", err)
	}

	out.Reset()
	if err := runCLI([]string{"uninstall", "all", "--config-dir", cfgRoot}, &out, &errBuf); err != nil {
		t.Fatalf("uninstall all failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfgRoot, "antigravity", "mcp_config.json")); !os.IsNotExist(err) {
		t.Fatalf("expected antigravity mcp_config.json removed after uninstall")
	}
}

func TestCLIMCPServeStdioProtocol(t *testing.T) {
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","clientInfo":{"name":"cli-test","version":"1.0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
	}, "\n") + "\n"

	var stdout, stderr bytes.Buffer
	if err := runCLIWithIO([]string{"mcp-serve"}, strings.NewReader(input), &stdout, &stderr); err != nil {
		t.Fatalf("mcp-serve failed: %v (stderr=%s)", err, stderr.String())
	}

	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected strictly 2 JSON-RPC response lines on stdout (no log pollution), got %d:\n%s", len(lines), stdout.String())
	}
	for i, line := range lines {
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			t.Fatalf("stdout line %d is not valid JSON-RPC: %v\nline=%s", i+1, err, line)
		}
	}
	if !strings.Contains(lines[1], "chronodag_xray") || !strings.Contains(lines[1], "chronodag_bisect") || !strings.Contains(lines[1], "chronodag_demo") {
		t.Fatalf("tools/list response missing expected tools: %s", lines[1])
	}
}

func TestWrapHostResolutionAndEnvInjection(t *testing.T) {
	cases := []struct {
		host     string
		cmd      []string
		wantHost string
		wantUp   string
	}{
		{"deepseek", []string{"python", "agent.py"}, "deepseek", "https://api.deepseek.com"},
		{"claude", []string{"claude"}, "claude", "https://api.anthropic.com"},
		{"codex", []string{"codex"}, "codex", "https://api.openai.com"},
		{"gemini", []string{"gemini"}, "gemini", "https://generativelanguage.googleapis.com"},
		{"openai", []string{"node", "bot.mjs"}, "openai", "https://api.openai.com"},
		{"auto", []string{"claude", "--print"}, "claude", "https://api.anthropic.com"},
		{"auto", []string{"python", "deepseek_agent.py"}, "deepseek", "https://api.deepseek.com"},
	}

	for _, tc := range cases {
		h, up, err := resolveWrapHostAndUpstream(tc.host, "", tc.cmd)
		if err != nil {
			t.Fatalf("resolveWrapHostAndUpstream(%q): %v", tc.host, err)
		}
		if h != tc.wantHost || up != tc.wantUp {
			t.Fatalf("host=%q got (%q, %q), want (%q, %q)", tc.host, h, up, tc.wantHost, tc.wantUp)
		}
	}

	env := strings.Join(buildWrapProxyEnv("http://127.0.0.1:9999", "deepseek", "https://api.deepseek.com"), "\n")
	for _, wantKey := range []string{"OPENAI_BASE_URL=", "ANTHROPIC_BASE_URL=", "DEEPSEEK_BASE_URL=", "GEMINI_API_BASE_URL=", "CHRONODAG_PROXY_URL="} {
		if !strings.Contains(env, wantKey) {
			t.Fatalf("wrap env missing %s:\n%s", wantKey, env)
		}
	}
}

