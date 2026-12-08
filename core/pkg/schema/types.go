// Package schema 定义 ChronoDAG 核心时空胶囊、执行有向无环图（DAG）、
// LLM/MCP 交互快照、Merkle 文件差异与反事实变异的跨模块共享数据结构契约。
// 本包保持零外部依赖与纯标准库实现，确保在原生 CLI 与 GOOS=js GOARCH=wasm 环境下完全一致。
package schema

import "time"

// 胶囊协议版本常量。
const (
	CapsuleVersionV1 = "1.0"
)

// 分支运行状态常量（Branch.Status）。
const (
	BranchStatusPassed  = "passed"
	BranchStatusFailed  = "failed"
	BranchStatusRunning = "running"
)

// 执行节点类型常量（ExecutionNode.Kind）。
const (
	NodeKindLLMRequest   = "llm_request"
	NodeKindLLMResponse  = "llm_response"
	NodeKindToolCall     = "tool_call"
	NodeKindToolResult   = "tool_result"
	NodeKindFSCheckpoint = "fs_checkpoint"
	NodeKindAssertion    = "assertion"
)

// LLM 服务提供商策略常量（LLMSnapshot.Provider）。
const (
	ProviderAnthropic = "anthropic"
	ProviderOpenAI    = "openai"
	ProviderGemini    = "gemini"
	ProviderVLLM      = "vllm"
	ProviderDeepSeek  = "deepseek"
)

// 反事实分叉变异类型常量（MutationSpec.Kind）。
const (
	MutationPromptEdit     = "prompt_edit"
	MutationToolOverride   = "tool_override"
	MutationModelSwitch    = "model_switch"
	MutationContextCompile = "context_compile"
)

// 文件系统变更状态常量（FSDiffEntry.Status）。
const (
	FSDiffAdded    = "added"
	FSDiffModified = "modified"
	FSDiffDeleted  = "deleted"
)

// Capsule 表示一个完整的 ChronoDAG 时空执行胶囊（对应 .atrace 归档内存模型）。
// 包含多平行宇宙分支拓扑、全部执行节点以及基于 SHA-256 去重的内容寻址 Blob 池。
type Capsule struct {
	Version       string                    `json:"version"`
	ID            string                    `json:"id"`
	Name          string                    `json:"name"`
	Description   string                    `json:"description"`
	CreatedAt     time.Time                 `json:"createdAt"`
	RootNodeID    string                    `json:"rootNodeID"`
	DefaultBranch string                    `json:"defaultBranch"`
	Branches      map[string]*Branch        `json:"branches"`
	Nodes         map[string]*ExecutionNode `json:"nodes"`
	Blobs         map[string][]byte         `json:"blobs,omitempty"`
}

// Branch 表示平行宇宙 DAG 中的一条执行分支时间线。
type Branch struct {
	Name             string        `json:"name"`
	HeadNodeID       string        `json:"headNodeID"`
	ParentBranch     string        `json:"parentBranch,omitempty"`
	ForkedFromNodeID string        `json:"forkedFromNodeID,omitempty"`
	Mutation         *MutationSpec `json:"mutation,omitempty"`
	Status           string        `json:"status"`
	Summary          string        `json:"summary,omitempty"`
}

// ExecutionNode 表示 Agent 执行轨迹中的单个原子状态节点。
type ExecutionNode struct {
	ID         string           `json:"id"`
	ParentID   string           `json:"parentID,omitempty"`
	Branch     string           `json:"branch"`
	Step       int              `json:"step"`
	Timestamp  time.Time        `json:"timestamp"`
	Kind       string           `json:"kind"`
	Label      string           `json:"label"`
	FSTreeHash string           `json:"fsTreeHash,omitempty"`
	LLM        *LLMSnapshot     `json:"llm,omitempty"`
	MCP        *MCPPayload      `json:"mcp,omitempty"`
	Assertion  *AssertionResult `json:"assertion,omitempty"`
	Mutation   *MutationSpec    `json:"mutation,omitempty"`
}

// LLMSnapshot 记录单次大模型推理请求与响应的完整上下文、Token 计量与延迟开销。
type LLMSnapshot struct {
	Provider     string     `json:"provider"`
	Model        string     `json:"model"`
	SystemPrompt string     `json:"systemPrompt,omitempty"`
	Tools        []ToolDef  `json:"tools,omitempty"`
	Messages     []Message  `json:"messages"`
	ResponseText string     `json:"responseText,omitempty"`
	ToolCalls    []ToolCall `json:"toolCalls,omitempty"`
	InputTokens  int        `json:"inputTokens"`
	OutputTokens int        `json:"outputTokens"`
	CachedTokens int        `json:"cachedTokens"`
	LatencyMs    int64      `json:"latencyMs"`
	TTFTMs       int64      `json:"ttftMs"`
	CostUSD      float64    `json:"costUSD"`
}

// ToolDef 描述暴露给 LLM 的单个函数/MCP 工具 Schema 定义。
type ToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Schema      map[string]any `json:"schema,omitempty"`
}

// Message 表示对话上下文窗口中的单条消息（user / assistant / tool / system）。
type Message struct {
	Role       string            `json:"role"`
	Content    string            `json:"content"`
	ToolCallID string            `json:"toolCallID,omitempty"`
	ToolName   string            `json:"toolName,omitempty"`
	Meta       map[string]string `json:"meta,omitempty"`
}

// ToolCall 表示助手发起的单个工具调用请求。
type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// MCPPayload 记录 Model Context Protocol (JSON-RPC 2.0) 调用请求与响应载荷。
type MCPPayload struct {
	Method     string         `json:"method"`
	ToolName   string         `json:"toolName,omitempty"`
	Params     map[string]any `json:"params,omitempty"`
	Result     string         `json:"result,omitempty"`
	Error      string         `json:"error,omitempty"`
	DurationMs int64          `json:"durationMs"`
}

// MutationSpec 描述从历史节点分叉平行宇宙时施加的反事实干预规则。
type MutationSpec struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
	Before string `json:"before,omitempty"`
	After  string `json:"after"`
	Note   string `json:"note,omitempty"`
}

// AssertionResult 记录针对工作区状态或轨迹执行的确定性测试/断言结果。
type AssertionResult struct {
	Command  string `json:"command"`
	ExitCode int    `json:"exitCode"`
	Passed   bool   `json:"passed"`
	Output   string `json:"output"`
}

// FSDiffEntry 描述两个 Merkle 文件树快照之间单个文件的增删改差异及行级 Unified Diff。
type FSDiffEntry struct {
	Path         string `json:"path"`
	Status       string `json:"status"`
	OldHash      string `json:"oldHash,omitempty"`
	NewHash      string `json:"newHash,omitempty"`
	UnifiedDiff  string `json:"unifiedDiff,omitempty"`
	LinesAdded   int    `json:"linesAdded"`
	LinesRemoved int    `json:"linesRemoved"`
}

// TotalCostUSD 汇总胶囊内所有节点的 LLM 调用总花费（美元）。
func (c *Capsule) TotalCostUSD() float64 {
	if c == nil {
		return 0
	}
	var total float64
	for _, n := range c.Nodes {
		if n != nil && n.LLM != nil {
			total += n.LLM.CostUSD
		}
	}
	return total
}

// Clone 深拷贝单条消息，确保编译器或分叉修改时互不污染。
func (m Message) Clone() Message {
	cp := m
	if m.Meta != nil {
		cp.Meta = make(map[string]string, len(m.Meta))
		for k, v := range m.Meta {
			cp.Meta[k] = v
		}
	}
	return cp
}

// Clone 深拷贝工具定义（含顶层 Schema Map 拷贝）。
func (t ToolDef) Clone() ToolDef {
	cp := t
	if t.Schema != nil {
		cp.Schema = make(map[string]any, len(t.Schema))
		for k, v := range t.Schema {
			cp.Schema[k] = v
		}
	}
	return cp
}

// Clone 深拷贝 LLMSnapshot。
func (s *LLMSnapshot) Clone() *LLMSnapshot {
	if s == nil {
		return nil
	}
	cp := *s
	if s.Tools != nil {
		cp.Tools = make([]ToolDef, len(s.Tools))
		for i, t := range s.Tools {
			cp.Tools[i] = t.Clone()
		}
	}
	if s.Messages != nil {
		cp.Messages = make([]Message, len(s.Messages))
		for i, m := range s.Messages {
			cp.Messages[i] = m.Clone()
		}
	}
	if s.ToolCalls != nil {
		cp.ToolCalls = make([]ToolCall, len(s.ToolCalls))
		copy(cp.ToolCalls, s.ToolCalls)
	}
	return &cp
}

// Clone 深拷贝 MCPPayload。
func (p *MCPPayload) Clone() *MCPPayload {
	if p == nil {
		return nil
	}
	cp := *p
	if p.Params != nil {
		cp.Params = make(map[string]any, len(p.Params))
		for k, v := range p.Params {
			cp.Params[k] = v
		}
	}
	return &cp
}

// Clone 深拷贝 MutationSpec。
func (m *MutationSpec) Clone() *MutationSpec {
	if m == nil {
		return nil
	}
	cp := *m
	return &cp
}

// Clone 深拷贝 AssertionResult。
func (a *AssertionResult) Clone() *AssertionResult {
	if a == nil {
		return nil
	}
	cp := *a
	return &cp
}

// Clone 深拷贝 ExecutionNode。
func (n *ExecutionNode) Clone() *ExecutionNode {
	if n == nil {
		return nil
	}
	cp := *n
	cp.LLM = n.LLM.Clone()
	cp.MCP = n.MCP.Clone()
	cp.Assertion = n.Assertion.Clone()
	cp.Mutation = n.Mutation.Clone()
	return &cp
}
