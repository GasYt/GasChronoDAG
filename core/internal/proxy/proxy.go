package proxy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/chronodag/chronodag/internal/compiler"
	"github.com/chronodag/chronodag/internal/kvcache"
	"github.com/chronodag/chronodag/pkg/schema"
)

// ProxyMode 定义透明代理的三种运行模式。
type ProxyMode string

const (
	ModeRecord ProxyMode = "RECORD"
	ModeReplay ProxyMode = "REPLAY"
	ModeFork   ProxyMode = "FORK"
)

// OnNodeRecordedHook 允许外部（如 CLI 的 Merkle 工作区快照器）在每步录制落盘前注入 FSTreeHash 等额外信息。
type OnNodeRecordedHook func(node *schema.ExecutionNode)

// Config 配置透明多协议代理服务器。
type Config struct {
	Mode           ProxyMode
	UpstreamURL    string
	Capsule        *schema.Capsule
	BranchName     string
	ForkFromNodeID string
	ForkAtStep     int
	NewBranchName  string
	Mutation       *schema.MutationSpec
	HTTPClient     *http.Client
	OnNodeRecorded OnNodeRecordedHook
}

// Server 实现并发安全、零外部依赖的多协议（OpenAI / Anthropic / Gemini）透明 HTTP/SSE 拦截代理。
type Server struct {
	mu           sync.Mutex
	cfg          Config
	client       *http.Client
	capsule      *schema.Capsule
	activeBranch string
	replayNodes    []*schema.ExecutionNode
	replayByHash   map[string]*schema.ExecutionNode
	wireBlobByNode map[string]string // key: nodeID + ":stream=..." -> 64-hex SHA-256 hash in Capsule.Blobs
	stepCursor     int
	forkCutoff   int
	forkParentID string
	forkedActive bool
}

// NewServer 根据给定配置创建透明代理实例，并预建 REPLAY / FORK 轨迹索引。
func NewServer(cfg Config) (*Server, error) {
	if cfg.Mode == "" {
		cfg.Mode = ModeRecord
	}
	capObj := cfg.Capsule
	if capObj == nil {
		now := time.Now().UTC()
		branch := cfg.BranchName
		if branch == "" {
			branch = "main"
		}
		capObj = &schema.Capsule{
			Version:       schema.CapsuleVersionV1,
			ID:            fmt.Sprintf("cap-%d", now.UnixNano()),
			Name:          "Proxy Recorded Session",
			Description:   "Recorded transparently via ChronoDAG HTTP/SSE proxy",
			CreatedAt:     now,
			DefaultBranch: branch,
			Branches: map[string]*schema.Branch{
				branch: {
					Name:   branch,
					Status: schema.BranchStatusRunning,
				},
			},
			Nodes: make(map[string]*schema.ExecutionNode),
			Blobs: make(map[string][]byte),
		}
	}
	if capObj.Branches == nil {
		capObj.Branches = make(map[string]*schema.Branch)
	}
	if capObj.Nodes == nil {
		capObj.Nodes = make(map[string]*schema.ExecutionNode)
	}
	if capObj.Blobs == nil {
		capObj.Blobs = make(map[string][]byte)
	}

	branch := cfg.BranchName
	if branch == "" {
		branch = capObj.DefaultBranch
	}
	if branch == "" {
		branch = "main"
		capObj.DefaultBranch = branch
	}
	if _, ok := capObj.Branches[branch]; !ok {
		capObj.Branches[branch] = &schema.Branch{
			Name:   branch,
			Status: schema.BranchStatusRunning,
		}
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 120 * time.Second}
	}

	srv := &Server{
		cfg:            cfg,
		client:         httpClient,
		capsule:        capObj,
		activeBranch:   branch,
		replayByHash:   make(map[string]*schema.ExecutionNode),
		wireBlobByNode: make(map[string]string),
	}

	// 构建源分支有序 LLM 节点序列供 REPLAY 与 FORK 前缀复用
	srv.indexReplayBranch(branch)

	if cfg.Mode == ModeFork {
		if err := srv.initForkState(); err != nil {
			return nil, err
		}
	}

	return srv, nil
}

func (s *Server) indexReplayBranch(branchName string) {
	steps, _, err := kvcache.ExtractBranchSteps(s.capsule, branchName)
	if err != nil {
		return
	}
	s.replayNodes = make([]*schema.ExecutionNode, 0, len(steps))
	for _, st := range steps {
		if node, ok := s.capsule.Nodes[st.NodeID]; ok && node != nil && node.LLM != nil {
			s.replayNodes = append(s.replayNodes, node)
			fp := FingerprintSnapshot(node.LLM)
			if _, exists := s.replayByHash[fp]; !exists {
				s.replayByHash[fp] = node
			}
		}
	}
}

func (s *Server) initForkState() error {
	newBranch := s.cfg.NewBranchName
	if newBranch == "" {
		newBranch = fmt.Sprintf("fork-%d", time.Now().Unix()%10000)
	}
	// 确定分叉截断位置（支持按 ForkFromNodeID 或 1-based ForkAtStep 指定）
	cutoffIdx := 0
	var forkAnchorID string

	if s.cfg.ForkFromNodeID != "" {
		found := -1
		for idx, n := range s.replayNodes {
			if n.ID == s.cfg.ForkFromNodeID {
				found = idx
				forkAnchorID = n.ID
				break
			}
		}
		if found < 0 {
			if n, ok := s.capsule.Nodes[s.cfg.ForkFromNodeID]; ok && n != nil {
				forkAnchorID = n.ID
				for idx, rn := range s.replayNodes {
					if rn.Step <= n.Step {
						cutoffIdx = idx + 1
					}
				}
			} else {
				return fmt.Errorf("proxy: forkFromNodeID %q not found in capsule", s.cfg.ForkFromNodeID)
			}
		} else {
			// 在该节点处分叉：此前节点零 Token 回放，从紧接的该步/下一步起执行反事实变异
			cutoffIdx = found
			if n := s.replayNodes[found]; n.ParentID != "" {
				forkAnchorID = n.ParentID
			} else {
				forkAnchorID = ""
			}
		}
	} else if s.cfg.ForkAtStep > 0 {
		for idx, n := range s.replayNodes {
			if n.Step < s.cfg.ForkAtStep {
				cutoffIdx = idx + 1
				forkAnchorID = n.ID
			}
		}
	}

	s.forkCutoff = cutoffIdx
	s.forkParentID = forkAnchorID
	s.capsule.Branches[newBranch] = &schema.Branch{
		Name:             newBranch,
		HeadNodeID:       forkAnchorID,
		ParentBranch:     s.activeBranch,
		ForkedFromNodeID: s.cfg.ForkFromNodeID,
		Mutation:         s.cfg.Mutation.Clone(),
		Status:           schema.BranchStatusRunning,
		Summary:          fmt.Sprintf("Counterfactual fork from %s", s.activeBranch),
	}
	s.activeBranch = newBranch
	return nil
}

// Capsule 返回代理当前持有或录制更新后的时空胶囊快照（深拷贝安全引用）。
func (s *Server) Capsule() *schema.Capsule {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.capsule
}

// StepCount 返回当前会话已处理的 LLM 请求总步数。
func (s *Server) StepCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stepCursor
}

// ServeHTTP 实现 http.Handler，透明拦截全部 LLM 请求并提供 /__chronodag/* 控制端点。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// 内置零侵入控制平面端点（供 Python SDK 与 CLI 探活及导出实时胶囊）
	switch r.URL.Path {
	case "/__chronodag/health":
		w.Header().Set("Content-Type", "application/json")
		s.mu.Lock()
		mode := s.cfg.Mode
		steps := s.stepCursor
		branch := s.activeBranch
		s.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":     true,
			"mode":   mode,
			"branch": branch,
			"steps":  steps,
		})
		return
	case "/__chronodag/capsule":
		w.Header().Set("Content-Type", "application/json")
		s.mu.Lock()
		raw, _ := json.Marshal(s.capsule)
		s.mu.Unlock()
		_, _ = w.Write(raw)
		return
	}

	reqBody, err := io.ReadAll(r.Body)
	_ = r.Body.Close()
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"failed reading request body: %v"}`, err), http.StatusBadRequest)
		return
	}

	hdrMap := make(map[string]string, len(r.Header))
	for k, vals := range r.Header {
		if len(vals) > 0 {
			hdrMap[strings.ToLower(k)] = vals[0]
		}
	}

	parsed, err := ParseLLMRequest(r.URL.Path, hdrMap, reqBody)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	mode := s.cfg.Mode
	curIdx := s.stepCursor
	s.stepCursor++
	forkCutoff := s.forkCutoff
	s.mu.Unlock()

	switch mode {
	case ModeReplay:
		s.handleReplay(w, parsed, curIdx)
	case ModeFork:
		if curIdx < forkCutoff {
			s.handleReplay(w, parsed, curIdx)
		} else {
			s.handleForkForward(w, r, parsed, reqBody, curIdx)
		}
	default:
		s.handleRecordForward(w, r, parsed, reqBody, curIdx, nil)
	}
}

func (s *Server) handleReplay(w http.ResponseWriter, parsed *ParsedRequest, cursorIdx int) {
	s.mu.Lock()
	var matched *schema.ExecutionNode
	fp := FingerprintSnapshot(parsed.Snapshot)
	if byHash, ok := s.replayByHash[fp]; ok {
		matched = byHash
	} else if cursorIdx >= 0 && cursorIdx < len(s.replayNodes) {
		matched = s.replayNodes[cursorIdx]
	} else if len(s.replayNodes) > 0 {
		matched = s.replayNodes[len(s.replayNodes)-1]
	}

	var rawBlob []byte
	var rawCT string
	if matched != nil && s.capsule.Blobs != nil {
		refKey := fmt.Sprintf("%s:stream=%v", matched.ID, parsed.Stream)
		if blobHash, okRef := s.wireBlobByNode[refKey]; okRef {
			if b, ok := s.capsule.Blobs[blobHash]; ok && len(b) > 0 {
				rawBlob = b
				if parsed.Stream {
					rawCT = "text/event-stream"
				} else {
					rawCT = "application/json"
				}
			}
		}
	}
	s.mu.Unlock()

	if matched == nil || matched.LLM == nil {
		http.Error(w, `{"error":"chronodag replay: no recorded LLM step available"}`, http.StatusNotFound)
		return
	}

	ct := rawCT
	payload := rawBlob
	if len(payload) == 0 {
		ct, payload = SynthesizeWireResponse(parsed.Provider, parsed.Stream, matched.LLM)
	}

	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-ChronoDAG-Mode", string(ModeReplay))
	w.Header().Set("X-ChronoDAG-Node-ID", matched.ID)
	w.Header().Set("X-ChronoDAG-Zero-Token", "true")
	w.WriteHeader(http.StatusOK)

	if parsed.Stream {
		writeSSEChunks(w, payload)
		return
	}
	_, _ = w.Write(payload)
}

func (s *Server) handleForkForward(
	w http.ResponseWriter,
	r *http.Request,
	parsed *ParsedRequest,
	origBody []byte,
	cursorIdx int,
) {
	s.mu.Lock()
	mut := s.cfg.Mutation.Clone()
	if !s.forkedActive {
		s.forkedActive = true
	}
	s.mu.Unlock()

	mutatedBody := origBody
	if mut != nil {
		applyCounterfactualMutation(parsed.Snapshot, mut, cursorIdx+1)
		if rewritten, err := RewriteWireRequestWithSnapshot(parsed.Provider, parsed.RawMap, parsed.Snapshot); err == nil {
			mutatedBody = rewritten
		}
	}

	// 若未配置在线 UpstreamURL（纯离线分叉仿真场景），自动合成确定性反事实响应并写入新分支
	upstream := s.resolveUpstream(r)
	if upstream == "" {
		synthSnap := parsed.Snapshot.Clone()
		synthSnap.InputTokens = kvcache.CountTokens(kvcache.SerializeSnapshot(synthSnap).RawText)
		synthSnap.ResponseText = fmt.Sprintf("[Counterfactual Fork %s] Applied mutation %s on target %q",
			s.activeBranch, safeMutationKind(mut), safeMutationTarget(mut))
		synthSnap.OutputTokens = kvcache.CountTokens(synthSnap.ResponseText)
		synthSnap.CostUSD = kvcache.GetPolicy(synthSnap.Provider).ComputeStepCost(synthSnap.InputTokens, 0)

		node := s.appendRecordedNode(synthSnap, cursorIdx+1, mut, nil, false)
		ct, payload := SynthesizeWireResponse(parsed.Provider, parsed.Stream, synthSnap)
		w.Header().Set("Content-Type", ct)
		w.Header().Set("X-ChronoDAG-Mode", string(ModeFork))
		w.Header().Set("X-ChronoDAG-Node-ID", node.ID)
		w.WriteHeader(http.StatusOK)
		if parsed.Stream {
			writeSSEChunks(w, payload)
		} else {
			_, _ = w.Write(payload)
		}
		return
	}

	s.handleRecordForward(w, r, parsed, mutatedBody, cursorIdx, mut)
}

func (s *Server) handleRecordForward(
	w http.ResponseWriter,
	r *http.Request,
	parsed *ParsedRequest,
	forwardBody []byte,
	cursorIdx int,
	appliedMut *schema.MutationSpec,
) {
	upstreamBase := s.resolveUpstream(r)
	if upstreamBase == "" {
		http.Error(w, `{"error":"chronodag proxy: upstream URL is not configured"}`, http.StatusBadGateway)
		return
	}

	targetURL := strings.TrimRight(upstreamBase, "/") + r.URL.RequestURI()
	// 若 Gemini 模型在 ModelSwitch 中被修改，同步替换 URL 路径中的模型名
	if appliedMut != nil && appliedMut.Kind == schema.MutationModelSwitch &&
		parsed.Provider == schema.ProviderGemini && appliedMut.After != "" {
		oldModel := extractGeminiModelFromPath(r.URL.Path)
		if oldModel != "" {
			targetURL = strings.Replace(targetURL, "/models/"+oldModel, "/models/"+appliedMut.After, 1)
		}
	}

	upReq, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, bytes.NewReader(forwardBody))
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"failed building upstream request: %v"}`, err), http.StatusInternalServerError)
		return
	}
	copyProxyHeaders(upReq.Header, r.Header)
	// 移除 Accept-Encoding 以确保代理层能直接无损解码 JSON / SSE 字节流（零乱码）
	upReq.Header.Del("Accept-Encoding")
	upReq.ContentLength = int64(len(forwardBody))

	startTime := time.Now()
	resp, err := s.client.Do(upReq)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"upstream transport error: %v"}`, err), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	for k, vals := range resp.Header {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	modeHdr := string(ModeRecord)
	if appliedMut != nil {
		modeHdr = string(ModeFork)
	}
	w.Header().Set("X-ChronoDAG-Mode", modeHdr)
	w.WriteHeader(resp.StatusCode)

	isSSE := parsed.Stream || strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream")
	flusher, canFlush := w.(http.Flusher)

	var captured bytes.Buffer
	var ttftMs int64 = -1
	buf := make([]byte, 4096)

	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if ttftMs < 0 {
				ttftMs = time.Since(startTime).Milliseconds()
			}
			chunk := buf[:n]
			_, _ = captured.Write(chunk)
			_, _ = w.Write(chunk)
			if isSSE && canFlush {
				flusher.Flush()
			}
		}
		if readErr != nil {
			break
		}
	}

	totalLatencyMs := time.Since(startTime).Milliseconds()
	if ttftMs < 0 {
		ttftMs = totalLatencyMs
	}

	rawResp := captured.Bytes()
	snap := parsed.Snapshot
	ParseLLMResponse(parsed.Provider, isSSE, rawResp, snap)

	if snap.InputTokens <= 0 {
		snap.InputTokens = kvcache.CountTokens(kvcache.SerializeSnapshot(snap).RawText)
	}
	if snap.OutputTokens <= 0 && snap.ResponseText != "" {
		snap.OutputTokens = kvcache.CountTokens(snap.ResponseText)
	}
	snap.TTFTMs = ttftMs
	snap.LatencyMs = totalLatencyMs
	if snap.CostUSD <= 0 {
		pol := kvcache.GetPolicy(snap.Provider)
		inCost := pol.ComputeStepCost(snap.InputTokens, snap.CachedTokens)
		outCost := (float64(snap.OutputTokens) / 1_000_000.0) * (pol.InputUSDPer1M * 4.0)
		snap.CostUSD = float64(int((inCost+outCost)*1e8+0.5)) / 1e8
	}

	s.appendRecordedNode(snap, cursorIdx+1, appliedMut, rawResp, isSSE)
}

func (s *Server) appendRecordedNode(
	snap *schema.LLMSnapshot,
	stepNum int,
	mut *schema.MutationSpec,
	rawWireResp []byte,
	isSSE bool,
) *schema.ExecutionNode {
	s.mu.Lock()

	br := s.capsule.Branches[s.activeBranch]
	if br == nil {
		br = &schema.Branch{Name: s.activeBranch, Status: schema.BranchStatusRunning}
		s.capsule.Branches[s.activeBranch] = br
	}

	parentID := br.HeadNodeID
	if s.cfg.Mode == ModeFork && parentID == "" && s.forkParentID != "" {
		parentID = s.forkParentID
	}

	nodeID := fmt.Sprintf("%s-step-%03d", s.activeBranch, stepNum)
	if _, exists := s.capsule.Nodes[nodeID]; exists {
		nodeID = fmt.Sprintf("%s-step-%03d-%d", s.activeBranch, stepNum, len(s.capsule.Nodes)+1)
	}

	node := &schema.ExecutionNode{
		ID:        nodeID,
		ParentID:  parentID,
		Branch:    s.activeBranch,
		Step:      stepNum,
		Timestamp: time.Now().UTC(),
		Kind:      schema.NodeKindLLMResponse,
		Label:     fmt.Sprintf("%s/%s step %d", snap.Provider, snap.Model, stepNum),
		LLM:       snap,
		Mutation:  mut.Clone(),
	}

	s.capsule.Nodes[nodeID] = node
	if s.capsule.RootNodeID == "" && parentID == "" {
		s.capsule.RootNodeID = nodeID
	}
	br.HeadNodeID = nodeID
	br.Status = schema.BranchStatusPassed

	if len(rawWireResp) > 0 {
		sum := sha256.Sum256(rawWireResp)
		blobHash := hex.EncodeToString(sum[:])
		cp := make([]byte, len(rawWireResp))
		copy(cp, rawWireResp)
		s.capsule.Blobs[blobHash] = cp
		refKey := fmt.Sprintf("%s:stream=%v", nodeID, isSSE)
		s.wireBlobByNode[refKey] = blobHash
	}

	hook := s.cfg.OnNodeRecorded
	s.mu.Unlock()

	// 在释放互斥锁且当前节点已完整写入胶囊后再触发外部回调（避免回调调用 Capsule() 发生重入死锁）
	if hook != nil {
		hook(node)
	}

	return node
}

func (s *Server) resolveUpstream(r *http.Request) string {
	if hdrUp := strings.TrimSpace(r.Header.Get("X-ChronoDAG-Upstream")); hdrUp != "" {
		return hdrUp
	}
	return strings.TrimSpace(s.cfg.UpstreamURL)
}

func applyCounterfactualMutation(snap *schema.LLMSnapshot, mut *schema.MutationSpec, stepNum int) {
	if snap == nil || mut == nil {
		return
	}
	switch mut.Kind {
	case schema.MutationPromptEdit:
		switch strings.ToLower(strings.TrimSpace(mut.Target)) {
		case "system", "system_prompt", "systemprompt":
			if mut.Before != "" && strings.Contains(snap.SystemPrompt, mut.Before) {
				snap.SystemPrompt = strings.ReplaceAll(snap.SystemPrompt, mut.Before, mut.After)
			} else {
				snap.SystemPrompt = mut.After
			}
		default:
			replaced := false
			if mut.Before != "" {
				if strings.Contains(snap.SystemPrompt, mut.Before) {
					snap.SystemPrompt = strings.ReplaceAll(snap.SystemPrompt, mut.Before, mut.After)
					replaced = true
				}
				for i := range snap.Messages {
					if strings.Contains(snap.Messages[i].Content, mut.Before) {
						snap.Messages[i].Content = strings.ReplaceAll(snap.Messages[i].Content, mut.Before, mut.After)
						replaced = true
					}
				}
			}
			if !replaced && len(snap.Messages) > 0 {
				last := len(snap.Messages) - 1
				snap.Messages[last].Content = mut.After
			} else if !replaced {
				snap.SystemPrompt = mut.After
			}
		}

	case schema.MutationModelSwitch:
		if mut.After != "" {
			snap.Model = mut.After
		}

	case schema.MutationToolOverride:
		for i := range snap.Messages {
			if snap.Messages[i].Role == "tool" &&
				(mut.Target == "" || strings.EqualFold(snap.Messages[i].ToolName, mut.Target) || snap.Messages[i].ToolCallID == mut.Target) {
				snap.Messages[i].Content = mut.After
			}
		}

	case schema.MutationContextCompile:
		opt := mut.After
		if opt == "" {
			opt = compiler.OptLevelO2
		}
		compiled, _, _, _ := compiler.CompileSnapshot(snap, stepNum, opt)
		if compiled != nil {
			*snap = *compiled
		}
	}
}

func copyProxyHeaders(dst, src http.Header) {
	for k, vals := range src {
		lower := strings.ToLower(k)
		if lower == "host" || lower == "content-length" || lower == "x-chronodag-upstream" {
			continue
		}
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}

func writeSSEChunks(w http.ResponseWriter, payload []byte) {
	flusher, canFlush := w.(http.Flusher)
	frames := bytes.SplitAfter(payload, []byte("\n\n"))
	for _, fr := range frames {
		if len(fr) == 0 {
			continue
		}
		_, _ = w.Write(fr)
		if canFlush {
			flusher.Flush()
		}
	}
}

func safeMutationKind(m *schema.MutationSpec) string {
	if m == nil {
		return "none"
	}
	return m.Kind
}

func safeMutationTarget(m *schema.MutationSpec) string {
	if m == nil {
		return ""
	}
	return m.Target
}
