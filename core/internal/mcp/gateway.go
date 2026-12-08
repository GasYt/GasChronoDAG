// Package mcp 实现 Model Context Protocol (MCP) JSON-RPC 2.0 透明双模拦截网关（stdio 与 HTTP）：
// 支持全量工具调用录制写入 ChronoDAG 时空胶囊，以及按步（Step）精确触发的离线 Mock 与故障注入（Fault Injection）。
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/chronodag/chronodag/pkg/schema"
)

// RPCError 表示标准 JSON-RPC 2.0 错误对象。
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// RPCMessage 表示单条 JSON-RPC 2.0 请求、通知或响应消息。
type RPCMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// Rule 定义按步、按方法或按工具名触发的 MCP 拦截策略（支持 Mock 响应、错误注入与延迟注入）。
type Rule struct {
	// Step 为 1-based MCP 请求序号；0 表示匹配所有步骤。
	Step int `json:"step,omitempty"`
	// Method 匹配 JSON-RPC method（如 "tools/call"、"tools/list"）；空字符串表示任意方法。
	Method string `json:"method,omitempty"`
	// ToolName 匹配 tools/call 的 params.name；空字符串表示任意工具。
	ToolName string `json:"toolName,omitempty"`
	// MockResult 非空时短路拦截，直接向客户端返回该 Mock 文本结果（封装为标准 MCP content 或原样 JSON）。
	MockResult string `json:"mockResult,omitempty"`
	// InjectError 非空时向客户端注入标准 JSON-RPC 错误。
	InjectError *RPCError `json:"injectError,omitempty"`
	// DelayMs 可选人工延迟（毫秒），用于复现超时与竞态故障。
	DelayMs int64 `json:"delayMs,omitempty"`
}

// GatewayConfig 配置 MCP 双模透明网关。
type GatewayConfig struct {
	Capsule     *schema.Capsule
	BranchName  string
	UpstreamURL string // HTTP 模式下的上游 MCP 服务器地址
	Rules       []Rule // 按步 Mock / 故障注入规则表
	HTTPClient  *http.Client
	OnRecorded  func(node *schema.ExecutionNode)
}

type pendingCall struct {
	step      int
	method    string
	toolName  string
	paramsMap map[string]any
	startTime time.Time
}

// Gateway 实现并发安全的 MCP JSON-RPC 2.0 stdio 与 HTTP 双模透明拦截网关。
type Gateway struct {
	mu          sync.Mutex
	cfg         GatewayConfig
	capsule     *schema.Capsule
	branch      string
	client      *http.Client
	callCounter int
	pending     map[string]*pendingCall
	rules       []Rule
	records     []schema.MCPPayload
}

// NewGateway 创建 MCP 拦截网关实例。
func NewGateway(cfg GatewayConfig) *Gateway {
	capObj := cfg.Capsule
	branch := cfg.BranchName
	if branch == "" {
		if capObj != nil && capObj.DefaultBranch != "" {
			branch = capObj.DefaultBranch
		} else {
			branch = "main"
		}
	}
	if capObj == nil {
		now := time.Now().UTC()
		capObj = &schema.Capsule{
			Version:       schema.CapsuleVersionV1,
			ID:            fmt.Sprintf("mcp-cap-%d", now.UnixNano()),
			Name:          "MCP Gateway Session",
			Description:   "Recorded via ChronoDAG MCP JSON-RPC 2.0 Gateway",
			CreatedAt:     now,
			DefaultBranch: branch,
			Branches: map[string]*schema.Branch{
				branch: {Name: branch, Status: schema.BranchStatusRunning},
			},
			Nodes: make(map[string]*schema.ExecutionNode),
			Blobs: make(map[string][]byte),
		}
	}
	if capObj.Branches == nil {
		capObj.Branches = make(map[string]*schema.Branch)
	}
	if _, ok := capObj.Branches[branch]; !ok {
		capObj.Branches[branch] = &schema.Branch{Name: branch, Status: schema.BranchStatusRunning}
	}
	if capObj.Nodes == nil {
		capObj.Nodes = make(map[string]*schema.ExecutionNode)
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 60 * time.Second}
	}

	rulesCopy := make([]Rule, len(cfg.Rules))
	copy(rulesCopy, cfg.Rules)

	return &Gateway{
		cfg:     cfg,
		capsule: capObj,
		branch:  branch,
		client:  httpClient,
		pending: make(map[string]*pendingCall),
		rules:   rulesCopy,
	}
}

// AddRule 动态追加一条按步 Mock 或故障注入规则。
func (g *Gateway) AddRule(r Rule) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.rules = append(g.rules, r)
}

// Records 返回网关累计录制的全部 MCPPayload 快照副本。
func (g *Gateway) Records() []schema.MCPPayload {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]schema.MCPPayload, len(g.records))
	copy(out, g.records)
	return out
}

// Capsule 返回网关关联的时空胶囊。
func (g *Gateway) Capsule() *schema.Capsule {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.capsule
}

// InterceptStdio 在客户端（Agent）与上游 MCP 子进程之间建立双向行分隔 JSON-RPC 2.0 透明拦截隧道。
// clientIn: 客户端发出的请求流；clientOut: 返回给客户端的响应流；
// serverIn: 转发给上游 MCP 进程的请求流；serverOut: 从上游 MCP 进程读取的响应流。
func (g *Gateway) InterceptStdio(
	ctx context.Context,
	clientIn io.Reader,
	clientOut io.Writer,
	serverIn io.Writer,
	serverOut io.Reader,
) error {
	var outMu sync.Mutex
	writeClient := func(line []byte) error {
		outMu.Lock()
		defer outMu.Unlock()
		if _, err := clientOut.Write(line); err != nil {
			return err
		}
		if !bytes.HasSuffix(line, []byte("\n")) {
			_, err := clientOut.Write([]byte("\n"))
			return err
		}
		return nil
	}

	errCh := make(chan error, 2)

	// 协程 1：读取上游 MCP 服务器响应并匹配录制，回写给客户端
	go func() {
		scanner := newLargeLineScanner(serverOut)
		for scanner.Scan() {
			select {
			case <-ctx.Done():
				errCh <- ctx.Err()
				return
			default:
			}
			raw := bytes.TrimSpace(scanner.Bytes())
			if len(raw) == 0 {
				continue
			}
			var msg RPCMessage
			if err := json.Unmarshal(raw, &msg); err == nil && len(msg.ID) > 0 && msg.Method == "" {
				g.completePendingCall(&msg)
			}
			if err := writeClient(raw); err != nil {
				errCh <- err
				return
			}
		}
		errCh <- scanner.Err()
	}()

	// 协程 2：读取客户端请求，匹配 Mock / 故障注入规则或透传至上游 MCP 服务器
	go func() {
		scanner := newLargeLineScanner(clientIn)
		for scanner.Scan() {
			select {
			case <-ctx.Done():
				errCh <- ctx.Err()
				return
			default:
			}
			raw := bytes.TrimSpace(scanner.Bytes())
			if len(raw) == 0 {
				continue
			}

			var msg RPCMessage
			if err := json.Unmarshal(raw, &msg); err != nil {
				// 非法 JSON 透传保持兼容
				_, _ = serverIn.Write(append(raw, '\n'))
				continue
			}

			// 若为 Request（含 method），检查规则引擎是否命中按步 Mock / 故障注入
			if msg.Method != "" {
				callInfo, matchedRule := g.registerCallAndMatchRule(&msg)
				if matchedRule != nil {
					if matchedRule.DelayMs > 0 {
						select {
						case <-time.After(time.Duration(matchedRule.DelayMs) * time.Millisecond):
						case <-ctx.Done():
							errCh <- ctx.Err()
							return
						}
					}
					respMsg := buildInjectedResponse(&msg, matchedRule)
					respBytes, _ := json.Marshal(respMsg)
					g.recordDirectPayload(callInfo, respMsg)
					if err := writeClient(respBytes); err != nil {
						errCh <- err
						return
					}
					continue
				}
			}

			// 未命中拦截规则：透明转发给上游 MCP 服务器
			if _, err := serverIn.Write(append(raw, '\n')); err != nil {
				errCh <- err
				return
			}
		}
		// 若 serverIn 实现了 Closer，通知上游输入结束以便响应循环正常退出
		if closer, ok := serverIn.(io.Closer); ok {
			_ = closer.Close()
		}
		errCh <- scanner.Err()
	}()

	err1 := <-errCh
	err2 := <-errCh
	if err1 != nil && err1 != context.Canceled {
		return err1
	}
	if err2 != nil && err2 != context.Canceled {
		return err2
	}
	return nil
}

// ServeHTTP 实现 HTTP 传输层 MCP JSON-RPC 2.0 透明拦截网关（支持录制、Mock 与故障注入）。
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"jsonrpc":"2.0","error":{"code":-32600,"message":"POST required"}}`, http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(r.Body)
	_ = r.Body.Close()
	if err != nil {
		http.Error(w, `{"jsonrpc":"2.0","error":{"code":-32700,"message":"read body error"}}`, http.StatusBadRequest)
		return
	}

	var msg RPCMessage
	if err := json.Unmarshal(body, &msg); err != nil {
		http.Error(w, `{"jsonrpc":"2.0","error":{"code":-32700,"message":"parse error"}}`, http.StatusBadRequest)
		return
	}

	callInfo, matchedRule := g.registerCallAndMatchRule(&msg)
	if matchedRule != nil {
		if matchedRule.DelayMs > 0 {
			time.Sleep(time.Duration(matchedRule.DelayMs) * time.Millisecond)
		}
		respMsg := buildInjectedResponse(&msg, matchedRule)
		g.recordDirectPayload(callInfo, respMsg)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-ChronoDAG-MCP-Intercepted", "true")
		_ = json.NewEncoder(w).Encode(respMsg)
		return
	}

	upstream := strings.TrimSpace(r.Header.Get("X-ChronoDAG-MCP-Upstream"))
	if upstream == "" {
		upstream = strings.TrimSpace(g.cfg.UpstreamURL)
	}
	if upstream == "" {
		http.Error(w, `{"jsonrpc":"2.0","error":{"code":-32000,"message":"no MCP upstream configured"}}`, http.StatusBadGateway)
		return
	}

	upReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, upstream, bytes.NewReader(body))
	if err != nil {
		http.Error(w, `{"jsonrpc":"2.0","error":{"code":-32603,"message":"upstream build error"}}`, http.StatusInternalServerError)
		return
	}
	upReq.Header.Set("Content-Type", "application/json")

	resp, err := g.client.Do(upReq)
	if err != nil {
		errResp := &RPCMessage{
			JSONRPC: "2.0",
			ID:      msg.ID,
			Error:   &RPCError{Code: -32002, Message: fmt.Sprintf("upstream MCP error: %v", err)},
		}
		g.recordDirectPayload(callInfo, errResp)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(errResp)
		return
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(resp.Body)
	var respMsg RPCMessage
	if err := json.Unmarshal(respBytes, &respMsg); err == nil {
		g.recordDirectPayload(callInfo, &respMsg)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(respBytes)
}

func (g *Gateway) registerCallAndMatchRule(msg *RPCMessage) (*pendingCall, *Rule) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.callCounter++
	step := g.callCounter
	toolName, paramsMap := extractToolAndParams(msg.Method, msg.Params)

	pc := &pendingCall{
		step:      step,
		method:    msg.Method,
		toolName:  toolName,
		paramsMap: paramsMap,
		startTime: time.Now(),
	}

	var matched *Rule
	for i := range g.rules {
		r := g.rules[i]
		if r.Step > 0 && r.Step != step {
			continue
		}
		if r.Method != "" && !strings.EqualFold(r.Method, msg.Method) {
			continue
		}
		if r.ToolName != "" && !strings.EqualFold(r.ToolName, toolName) {
			continue
		}
		cp := r
		matched = &cp
		break
	}

	// 仅在转发至上游且存在请求 ID 时登记 pending 映射表
	if matched == nil && len(msg.ID) > 0 {
		g.pending[canonicalRPCID(msg.ID)] = pc
	}
	return pc, matched
}

func (g *Gateway) completePendingCall(resp *RPCMessage) {
	g.mu.Lock()
	idKey := canonicalRPCID(resp.ID)
	pc, ok := g.pending[idKey]
	if ok {
		delete(g.pending, idKey)
	}
	g.mu.Unlock()

	if !ok || pc == nil {
		return
	}
	g.recordDirectPayload(pc, resp)
}

func (g *Gateway) recordDirectPayload(pc *pendingCall, resp *RPCMessage) {
	if pc == nil {
		return
	}
	durationMs := time.Since(pc.startTime).Milliseconds()
	payload := schema.MCPPayload{
		Method:     pc.method,
		ToolName:   pc.toolName,
		Params:     pc.paramsMap,
		DurationMs: durationMs,
	}
	if resp != nil {
		if resp.Error != nil {
			payload.Error = fmt.Sprintf("[%d] %s", resp.Error.Code, resp.Error.Message)
		} else if len(resp.Result) > 0 {
			payload.Result = string(resp.Result)
		}
	}

	g.mu.Lock()

	g.records = append(g.records, payload)
	br := g.capsule.Branches[g.branch]
	if br == nil {
		br = &schema.Branch{Name: g.branch, Status: schema.BranchStatusRunning}
		g.capsule.Branches[g.branch] = br
	}

	nodeID := fmt.Sprintf("mcp-%s-%03d", g.branch, pc.step)
	if _, exists := g.capsule.Nodes[nodeID]; exists {
		nodeID = fmt.Sprintf("mcp-%s-%03d-%d", g.branch, pc.step, len(g.capsule.Nodes)+1)
	}
	label := pc.method
	if pc.toolName != "" {
		label = fmt.Sprintf("mcp:%s(%s)", pc.method, pc.toolName)
	}

	node := &schema.ExecutionNode{
		ID:        nodeID,
		ParentID:  br.HeadNodeID,
		Branch:    g.branch,
		Step:      len(g.capsule.Nodes) + 1,
		Timestamp: time.Now().UTC(),
		Kind:      schema.NodeKindToolResult,
		Label:     label,
		MCP:       &payload,
	}
	g.capsule.Nodes[nodeID] = node
	if g.capsule.RootNodeID == "" && node.ParentID == "" {
		g.capsule.RootNodeID = nodeID
	}
	br.HeadNodeID = nodeID
	onRec := g.cfg.OnRecorded
	g.mu.Unlock()

	// 释放锁且节点完成注册后再执行回调，避免回调内访问 Capsule()/Records() 导致重入死锁
	if onRec != nil {
		onRec(node)
	}
}

func buildInjectedResponse(req *RPCMessage, rule *Rule) *RPCMessage {
	resp := &RPCMessage{
		JSONRPC: "2.0",
		ID:      req.ID,
	}
	if rule.InjectError != nil {
		cp := *rule.InjectError
		resp.Error = &cp
		return resp
	}
	// 若 MockResult 本身已是合法 JSON 对象/数组则原样透传，否则包装为标准 MCP tool result 结构
	trimmed := strings.TrimSpace(rule.MockResult)
	if (strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}")) ||
		(strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]")) {
		if json.Valid([]byte(trimmed)) {
			resp.Result = json.RawMessage(trimmed)
			return resp
		}
	}
	wrapped, _ := json.Marshal(map[string]any{
		"content": []map[string]any{
			{"type": "text", "text": rule.MockResult},
		},
		"isError": false,
	})
	resp.Result = wrapped
	return resp
}

func extractToolAndParams(method string, rawParams json.RawMessage) (string, map[string]any) {
	if len(bytes.TrimSpace(rawParams)) == 0 {
		return "", nil
	}
	var params map[string]any
	if err := json.Unmarshal(rawParams, &params); err != nil {
		return "", nil
	}
	toolName := ""
	if method == "tools/call" {
		if name, ok := params["name"].(string); ok {
			toolName = name
		}
	}
	return toolName, params
}

func canonicalRPCID(raw json.RawMessage) string {
	return strings.TrimSpace(string(raw))
}

func newLargeLineScanner(r io.Reader) *bufio.Scanner {
	sc := bufio.NewScanner(r)
	// 支持最大 4MB 的单条 MCP 工具响应（如大文件内容读取）
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	return sc
}
