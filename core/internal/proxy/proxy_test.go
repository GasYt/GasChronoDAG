package proxy

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chronodag/chronodag/internal/atrace"
	"github.com/chronodag/chronodag/pkg/schema"
)

func TestProxyRecordReplayAndForkAcrossProtocols(t *testing.T) {
	upstreamHits := 0

	// 本地离线多协议 Mock LLM 上游服务器（同时支持 OpenAI JSON/SSE、Anthropic 与 Gemini）
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits++
		body, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()

		var req map[string]any
		_ = json.Unmarshal(body, &req)
		stream, _ := req["stream"].(bool)

		switch {
		case strings.Contains(r.URL.Path, "/v1/messages"):
			w.Header().Set("Content-Type", "application/json")
			sysText, _ := req["system"].(string)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":    "msg_mock_1",
				"type":  "message",
				"role":  "assistant",
				"model": req["model"],
				"content": []map[string]any{
					{"type": "text", "text": "Anthropic ACK: " + sysText},
				},
				"usage": map[string]any{
					"input_tokens":            120,
					"cache_read_input_tokens": 64,
					"output_tokens":           18,
				},
			})

		case strings.Contains(r.URL.Path, ":generateContent"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"candidates": []map[string]any{{
					"content": map[string]any{
						"role":  "model",
						"parts": []map[string]any{{"text": "Gemini deterministic reply"}},
					},
				}},
				"usageMetadata": map[string]any{
					"promptTokenCount":     88,
					"candidatesTokenCount": 12,
				},
			})

		case stream:
			w.Header().Set("Content-Type", "text/event-stream")
			fl, _ := w.(http.Flusher)
			chunks := []string{"Hello ", "from ", "OpenAI ", "SSE!"}
			for _, ch := range chunks {
				fmt.Fprintf(w, "data: {\"id\":\"c1\",\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"content\":%q}}]}\n\n", ch)
				if fl != nil {
					fl.Flush()
				}
			}
			fmt.Fprint(w, "data: [DONE]\n\n")

		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":    "chatcmpl-1",
				"model": req["model"],
				"choices": []map[string]any{{
					"index":   0,
					"message": map[string]any{"role": "assistant", "content": "OpenAI JSON reply"},
				}},
				"usage": map[string]any{"prompt_tokens": 64, "completion_tokens": 10},
			})
		}
	}))
	defer upstream.Close()

	// 阶段 1：RECORD 录制 3 种协议请求（含 SSE 流式）
	recProxy, err := NewServer(Config{
		Mode:        ModeRecord,
		UpstreamURL: upstream.URL,
		BranchName:  "main",
	})
	if err != nil {
		t.Fatalf("NewServer(RECORD) failed: %v", err)
	}
	recSrv := httptest.NewServer(recProxy)
	defer recSrv.Close()

	// 1a. OpenAI SSE Streaming
	oaiReq := `{"model":"gpt-4o","stream":true,"messages":[{"role":"system","content":"You are fast"},{"role":"user","content":"Stream please"}]}`
	resp1, err := http.Post(recSrv.URL+"/v1/chat/completions", "application/json", strings.NewReader(oaiReq))
	if err != nil {
		t.Fatalf("OpenAI SSE POST failed: %v", err)
	}
	sseBytes, _ := io.ReadAll(resp1.Body)
	_ = resp1.Body.Close()
	if !strings.Contains(string(sseBytes), "OpenAI ") {
		t.Fatalf("unexpected SSE body: %s", string(sseBytes))
	}

	// 1b. Anthropic Messages
	anthReq := `{"model":"claude-sonnet-4","system":"Strict JWT checker","messages":[{"role":"user","content":"Verify token"}]}`
	resp2, err := http.Post(recSrv.URL+"/v1/messages", "application/json", strings.NewReader(anthReq))
	if err != nil {
		t.Fatalf("Anthropic POST failed: %v", err)
	}
	anthBytes, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if !strings.Contains(string(anthBytes), "Anthropic ACK: Strict JWT checker") {
		t.Fatalf("unexpected Anthropic body: %s", string(anthBytes))
	}

	// 1c. Gemini generateContent
	gemReq := `{"contents":[{"role":"user","parts":[{"text":"Check Merkle hash"}]}]}`
	resp3, err := http.Post(recSrv.URL+"/v1beta/models/gemini-2.5-pro:generateContent", "application/json", strings.NewReader(gemReq))
	if err != nil {
		t.Fatalf("Gemini POST failed: %v", err)
	}
	gemBytes, _ := io.ReadAll(resp3.Body)
	_ = resp3.Body.Close()
	if !strings.Contains(string(gemBytes), "Gemini deterministic reply") {
		t.Fatalf("unexpected Gemini body: %s", string(gemBytes))
	}

	if upstreamHits != 3 {
		t.Fatalf("expected 3 upstream hits during RECORD, got %d", upstreamHits)
	}
	recordedCap := recProxy.Capsule()
	if len(recordedCap.Nodes) != 3 {
		t.Fatalf("expected 3 recorded DAG nodes, got %d", len(recordedCap.Nodes))
	}

	// 验证录制的胶囊可直接无损打包为 .atrace 二进制归档并解包（严格校验 Blobs SHA-256 寻址完整性）
	atraceRaw, err := atrace.Encode(recordedCap)
	if err != nil {
		t.Fatalf("atrace.Encode(recordedCap) failed: %v", err)
	}
	reloadedCap, err := atrace.Decode(atraceRaw)
	if err != nil {
		t.Fatalf("atrace.Decode failed: %v", err)
	}

	// 阶段 2：REPLAY 零 Token 离线确定性回放（使用经 .atrace 往返的胶囊，断言上游零调用！）
	hitsBeforeReplay := upstreamHits
	repProxy, err := NewServer(Config{
		Mode:       ModeReplay,
		Capsule:    reloadedCap,
		BranchName: "main",
	})
	if err != nil {
		t.Fatalf("NewServer(REPLAY) failed: %v", err)
	}
	repSrv := httptest.NewServer(repProxy)
	defer repSrv.Close()

	rep1, err := http.Post(repSrv.URL+"/v1/chat/completions", "application/json", strings.NewReader(oaiReq))
	if err != nil {
		t.Fatalf("Replay 1 failed: %v", err)
	}
	rep1Body, _ := io.ReadAll(rep1.Body)
	_ = rep1.Body.Close()
	if rep1.Header.Get("X-ChronoDAG-Zero-Token") != "true" ||
		!strings.Contains(string(rep1Body), "Hello from OpenAI SSE!") ||
		!strings.Contains(string(rep1Body), "data: [DONE]") {
		t.Fatalf("replay SSE mismatch: got %q", string(rep1Body))
	}

	rep2, err := http.Post(repSrv.URL+"/v1/messages", "application/json", strings.NewReader(anthReq))
	if err != nil {
		t.Fatalf("Replay 2 failed: %v", err)
	}
	rep2Body, _ := io.ReadAll(rep2.Body)
	_ = rep2.Body.Close()
	if !strings.Contains(string(rep2Body), "Anthropic ACK: Strict JWT checker") {
		t.Fatalf("replay Anthropic mismatch: got %q", string(rep2Body))
	}
	if upstreamHits != hitsBeforeReplay {
		t.Fatalf("REPLAY leaked %d upstream call(s)!", upstreamHits-hitsBeforeReplay)
	}

	// 阶段 3：FORK 反事实分叉（第 1 步零 Token 回放，第 2 步起注入 prompt_edit 反事实干预转发上游）
	forkProxy, err := NewServer(Config{
		Mode:          ModeFork,
		UpstreamURL:   upstream.URL,
		Capsule:       recordedCap,
		BranchName:    "main",
		ForkAtStep:    2,
		NewBranchName: "fix-clock-skew",
		Mutation: &schema.MutationSpec{
			Kind:   schema.MutationPromptEdit,
			Target: "system",
			Before: "Strict JWT checker",
			After:  "Clock-skew tolerant JWT checker (+30s leeway)",
		},
	})
	if err != nil {
		t.Fatalf("NewServer(FORK) failed: %v", err)
	}
	forkSrv := httptest.NewServer(forkProxy)
	defer forkSrv.Close()

	// Step 1 (< ForkAtStep=2)：应直接走 REPLAY，不触发上游请求
	f1, _ := http.Post(forkSrv.URL+"/v1/chat/completions", "application/json", strings.NewReader(oaiReq))
	_, _ = io.ReadAll(f1.Body)
	_ = f1.Body.Close()
	if f1.Header.Get("X-ChronoDAG-Mode") != string(ModeReplay) || upstreamHits != hitsBeforeReplay {
		t.Fatalf("expected step 1 before fork point to replay with 0 upstream hits")
	}

	// Step 2 (>= ForkAtStep=2)：应施加反事实变异并请求上游，写入新分支节点
	f2, _ := http.Post(forkSrv.URL+"/v1/messages", "application/json", strings.NewReader(anthReq))
	f2Body, _ := io.ReadAll(f2.Body)
	_ = f2.Body.Close()
	if !strings.Contains(string(f2Body), "Clock-skew tolerant JWT checker (+30s leeway)") {
		t.Fatalf("expected counterfactual mutated response, got: %s", string(f2Body))
	}
	if _, ok := recordedCap.Branches["fix-clock-skew"]; !ok {
		t.Fatalf("expected new fork branch 'fix-clock-skew' in capsule")
	}
}

// TestOnNodeRecordedCallbackCallsCapsuleWithoutDeadlock 回归测试：确保 OnNodeRecorded 回调内
// 安全调用 proxySrv.Capsule() 与 atrace.Encode() 不会引发互斥锁重入死锁，且当前新节点已完整入图。
func TestOnNodeRecordedCallbackCallsCapsuleWithoutDeadlock(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":    "chatcmpl-cb",
			"model": "gpt-4o-mini",
			"choices": []map[string]any{{
				"index":   0,
				"message": map[string]any{"role": "assistant", "content": "Callback safe reply"},
			}},
			"usage": map[string]any{"prompt_tokens": 18, "completion_tokens": 6},
		})
	}))
	defer upstream.Close()

	var srv *Server
	hookCalled := false
	var err error
	srv, err = NewServer(Config{
		Mode:        ModeRecord,
		UpstreamURL: upstream.URL,
		BranchName:  "main",
		OnNodeRecorded: func(node *schema.ExecutionNode) {
			hookCalled = true
			capObj := srv.Capsule()
			if capObj == nil || capObj.Nodes[node.ID] == nil {
				t.Errorf("expected recorded node %q already present in capsule inside hook", node.ID)
				return
			}
			if _, encErr := atrace.Encode(capObj); encErr != nil {
				t.Errorf("atrace.Encode inside OnNodeRecorded failed: %v", encErr)
			}
		},
	})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	ts := httptest.NewServer(srv)
	defer ts.Close()

	resp, err := http.Post(ts.URL+"/v1/chat/completions", "application/json",
		strings.NewReader(`{"model":"gpt-4o-mini","messages":[{"role":"user","content":"ping"}]}`))
	if err != nil {
		t.Fatalf("POST failed: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	if !hookCalled {
		t.Fatalf("expected OnNodeRecorded callback to be invoked")
	}
}
