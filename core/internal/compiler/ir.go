// Package compiler 实现 ChronoDAG 上下文编译器（ContextCC）：
// 将非结构化对话消息流提升为类型化 Context IR 与 Def-Use 数据流依赖图，
// 并按 O0 / O1 / O2 / O3 四个优化等级执行前缀规范化、死读消除、失败循环折叠与虚拟页换出，
// 同时联动 kvcache 引擎量化编译前后的缓存命中率提升、Token 缩减率与真实美元节省。
package compiler

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/chronodag/chronodag/internal/kvcache"
	"github.com/chronodag/chronodag/pkg/schema"
)

// Context IR 节点语义分类常量。
const (
	IRKindStaticSystem = "StaticSystem"
	IRKindToolSchema   = "ToolSchema"
	IRKindFileRead     = "FileRead"
	IRKindFileWrite    = "FileWrite"
	IRKindErrorTrace   = "ErrorTrace"
	IRKindReasoning    = "Reasoning"
	IRKindUserTurn     = "UserTurn"
)

// Context IR 节点编译后状态常量。
const (
	IRStatusKept       = "kept"
	IRStatusHoisted    = "hoisted"
	IRStatusEliminated = "eliminated"
	IRStatusFolded     = "folded"
	IRStatusPagedOut   = "paged_out"
)

// 优化等级常量。
const (
	OptLevelO0 = "O0"
	OptLevelO1 = "O1"
	OptLevelO2 = "O2"
	OptLevelO3 = "O3"
)

// Pass 名称常量。
const (
	PassCanonicalPrefixHoist = "CanonicalPrefixHoist"
	PassDeadReadElimination  = "DeadReadElimination"
	PassFailedLoopFolding    = "FailedLoopFolding"
	PassVirtualPageSwap      = "VirtualPageSwap"
)

// IRNode 表示提升后的单个上下文中间表示（Context IR）基本块。
type IRNode struct {
	ID                string `json:"id"`
	Kind              string `json:"kind"`
	Step              int    `json:"step"`
	MessageIndex      int    `json:"messageIndex"`
	Role              string `json:"role"`
	ResourceKey       string `json:"resourceKey,omitempty"`
	ContentHash       string `json:"contentHash"`
	OriginalTokens    int    `json:"originalTokens"`
	CompiledTokens    int    `json:"compiledTokens"`
	Status            string `json:"status"`
	PassApplied       string `json:"passApplied,omitempty"`
	HasDynamicEntropy bool   `json:"hasDynamicEntropy,omitempty"`
	Preview           string `json:"preview"`
}

// IREdge 表示 Context IR 节点之间的 Def-Use、覆盖（Overwrite）、读写依赖或重试链有向边。
type IREdge struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Kind     string `json:"kind"`
	Resource string `json:"resource,omitempty"`
}

// VirtualPage 记录 O3 VirtualPageSwap 换出至内容寻址页表的冷上下文页目录项。
type VirtualPage struct {
	PageID         string `json:"pageID"`
	Kind           string `json:"kind"`
	ResourceKey    string `json:"resourceKey,omitempty"`
	ContentHash    string `json:"contentHash"`
	OriginalTokens int    `json:"originalTokens"`
	Summary        string `json:"summary"`
}

// CompilerDiff 记录单个编译 Pass 对特定上下文分区的精确变换前后对比与节省词元数。
type CompilerDiff struct {
	Pass         string `json:"pass"`
	Step         int    `json:"step"`
	Target       string `json:"target"`
	Before       string `json:"before"`
	After        string `json:"after"`
	TokensBefore int    `json:"tokensBefore"`
	TokensAfter  int    `json:"tokensAfter"`
	SavedTokens  int    `json:"savedTokens"`
	Reason       string `json:"reason"`
}

var (
	reIRTimestamp = regexp.MustCompile(`20\d{2}[-/]\d{2}[-/]\d{2}[T\s]\d{2}:\d{2}(:\d{2}(\.\d+)?(Z|[+-]\d{2}:?\d{2})?)?`)
	reIRUUID      = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	reIREpochLine = regexp.MustCompile(`(?im)^(.*?\b(?:timestamp|current[_-]?time|utc|epoch|now)\b[^0-9\n]*)(1[6-9]\d{8}(?:\d{3})?)(.*)$`)
	reIRNonceLine = regexp.MustCompile(`(?im)^(.*?\b(?:session[_-]?id|request[_-]?id|trace[_-]?id|nonce)\b\s*[:=]\s*)([A-Za-z0-9._-]{8,})(.*)$`)

	reFilePathHeader = regexp.MustCompile(`(?im)(?:^|\s|["'(])(?:path|file|filepath|filename|target|--- a|\+\+\+ b)\s*[:=]?\s*["']?([A-Za-z0-9_./\\-]+\.[A-Za-z0-9]{1,8})["']?`)
	reGenericPath    = regexp.MustCompile(`([A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)+\.[A-Za-z0-9]{1,8})`)
	reErrorSignature = regexp.MustCompile(`(?im)(--- FAIL:|\bFAIL\s+[A-Za-z0-9_./-]+|Traceback \(most recent call last\):|\bpanic:|\bAssertionError\b|\bexit status [1-9]\d*|\bexit code [1-9]\d*|\bcompilation failed\b|\bsyntax error\b|\bnpm ERR!|\bFAILED\b.*::)`)
)

// LiftSnapshotToIR 将单步 LLMSnapshot 提升为结构化 IR 节点列表与 Def-Use 依赖边。
func LiftSnapshotToIR(snap *schema.LLMSnapshot, stepNum int) ([]IRNode, []IREdge) {
	if snap == nil {
		return nil, nil
	}
	nodes := make([]IRNode, 0, 1+len(snap.Tools)+len(snap.Messages))

	// 1. StaticSystem 节点
	sysTokens := kvcache.CountTokens(snap.SystemPrompt)
	sysHasEntropy := hasVolatileEntropy(snap.SystemPrompt)
	sysID := "ir_sys_0"
	nodes = append(nodes, IRNode{
		ID:                sysID,
		Kind:              IRKindStaticSystem,
		Step:              stepNum,
		MessageIndex:      -1,
		Role:              "system",
		ContentHash:       shortHash(snap.SystemPrompt),
		OriginalTokens:    sysTokens,
		CompiledTokens:    sysTokens,
		Status:            IRStatusKept,
		HasDynamicEntropy: sysHasEntropy,
		Preview:           compactPreview(snap.SystemPrompt, 88),
	})

	// 2. ToolSchema 节点
	toolNodeByName := make(map[string]string, len(snap.Tools))
	for i, tool := range snap.Tools {
		rawTool, _ := json.Marshal(tool)
		toks := kvcache.CountTokens(string(rawTool))
		tid := fmt.Sprintf("ir_tool_%d", i)
		toolNodeByName[strings.ToLower(tool.Name)] = tid
		nodes = append(nodes, IRNode{
			ID:             tid,
			Kind:           IRKindToolSchema,
			Step:           stepNum,
			MessageIndex:   -1,
			Role:           "tool_schema",
			ResourceKey:    tool.Name,
			ContentHash:    shortHash(string(rawTool)),
			OriginalTokens: toks,
			CompiledTokens: toks,
			Status:         IRStatusKept,
			Preview:        compactPreview(fmt.Sprintf("%s: %s", tool.Name, tool.Description), 88),
		})
	}

	// 3. Messages 对话消息节点分类与资源键提取
	callIDToPath := indexToolCallPaths(snap)
	msgNodeIDs := make([]string, len(snap.Messages))

	for idx, msg := range snap.Messages {
		var prevMsg *schema.Message
		if idx > 0 {
			prevMsg = &snap.Messages[idx-1]
		}
		kind, resKey := classifyMessageIR(msg, prevMsg, callIDToPath)
		toks := kvcache.CountTokens(msg.Content)
		nid := fmt.Sprintf("ir_msg_%d", idx)
		msgNodeIDs[idx] = nid
		nodes = append(nodes, IRNode{
			ID:                nid,
			Kind:              kind,
			Step:              stepNum,
			MessageIndex:      idx,
			Role:              msg.Role,
			ResourceKey:       resKey,
			ContentHash:       shortHash(msg.Content),
			OriginalTokens:    toks,
			CompiledTokens:    toks,
			Status:            IRStatusKept,
			HasDynamicEntropy: kind == IRKindStaticSystem && hasVolatileEntropy(msg.Content),
			Preview:           compactPreview(msg.Content, 88),
		})
	}

	// 4. 构建 Def-Use、Read-After-Write、Overwrite 与 Retry-Chain 依赖图
	edges := buildDefUseEdges(nodes, snap.Messages, toolNodeByName, msgNodeIDs)
	return nodes, edges
}

func buildDefUseEdges(
	nodes []IRNode,
	messages []schema.Message,
	toolNodeByName map[string]string,
	msgNodeIDs []string,
) []IREdge {
	edges := make([]IREdge, 0, len(nodes)*2)
	lastReadByPath := make(map[string]string)
	lastWriteByPath := make(map[string]string)
	var prevErrorNodeID string
	var prevTurnID string

	// 建立消息节点起始偏移
	msgOffset := len(nodes) - len(messages)
	if msgOffset < 0 {
		msgOffset = 0
	}

	for idx, msg := range messages {
		node := nodes[msgOffset+idx]
		nid := msgNodeIDs[idx]

		// ToolSchema -> Tool 实际调用的 def-use 边
		if msg.ToolName != "" {
			if schemaID, ok := toolNodeByName[strings.ToLower(msg.ToolName)]; ok {
				edges = append(edges, IREdge{
					From:     schemaID,
					To:       nid,
					Kind:     "def-use",
					Resource: msg.ToolName,
				})
			}
		}

		switch node.Kind {
		case IRKindFileRead:
			if node.ResourceKey != "" {
				// 若此前存在对同一文件的写入，建立 read-after-write 数据流边
				if wID, ok := lastWriteByPath[node.ResourceKey]; ok {
					edges = append(edges, IREdge{
						From:     wID,
						To:       nid,
						Kind:     "read-after-write",
						Resource: node.ResourceKey,
					})
				}
				// 若此前存在对同一文件的旧读取，建立 overwrite（重读杀死旧读）边
				if rID, ok := lastReadByPath[node.ResourceKey]; ok {
					edges = append(edges, IREdge{
						From:     rID,
						To:       nid,
						Kind:     "overwrite",
						Resource: node.ResourceKey,
					})
				}
				lastReadByPath[node.ResourceKey] = nid
			}
			prevErrorNodeID = ""

		case IRKindFileWrite:
			if node.ResourceKey != "" {
				// 若先读后写同一文件，建立 def-use 与 overwrite 边
				if rID, ok := lastReadByPath[node.ResourceKey]; ok {
					edges = append(edges, IREdge{
						From:     rID,
						To:       nid,
						Kind:     "overwrite",
						Resource: node.ResourceKey,
					})
				}
				if wID, ok := lastWriteByPath[node.ResourceKey]; ok {
					edges = append(edges, IREdge{
						From:     wID,
						To:       nid,
						Kind:     "overwrite",
						Resource: node.ResourceKey,
					})
				}
				lastWriteByPath[node.ResourceKey] = nid
			}
			prevErrorNodeID = ""

		case IRKindErrorTrace:
			if prevTurnID != "" {
				edges = append(edges, IREdge{
					From:     prevTurnID,
					To:       nid,
					Kind:     "def-use",
					Resource: node.ResourceKey,
				})
			}
			if prevErrorNodeID != "" {
				edges = append(edges, IREdge{
					From:     prevErrorNodeID,
					To:       nid,
					Kind:     "retry-chain",
					Resource: node.ResourceKey,
				})
			}
			prevErrorNodeID = nid

		case IRKindReasoning:
			if prevErrorNodeID != "" {
				edges = append(edges, IREdge{
					From: prevErrorNodeID,
					To:   nid,
					Kind: "retry-chain",
				})
			} else if prevTurnID != "" {
				edges = append(edges, IREdge{
					From: prevTurnID,
					To:   nid,
					Kind: "temporal",
				})
			}

		case IRKindUserTurn:
			if prevTurnID != "" {
				edges = append(edges, IREdge{
					From: prevTurnID,
					To:   nid,
					Kind: "temporal",
				})
			}
			prevErrorNodeID = ""
		}

		prevTurnID = nid
	}

	return edges
}

func classifyMessageIR(
	msg schema.Message,
	prevMsg *schema.Message,
	callIDToPath map[string]string,
) (kind string, resourceKey string) {
	if msg.Meta != nil {
		if explicitKind := msg.Meta["ir_kind"]; explicitKind != "" {
			return explicitKind, normalizeResourcePath(msg.Meta["path"])
		}
	}

	role := strings.ToLower(strings.TrimSpace(msg.Role))
	toolLower := strings.ToLower(strings.TrimSpace(msg.ToolName))
	path := extractMessagePath(msg, prevMsg, callIDToPath)

	if role == "system" {
		return IRKindStaticSystem, ""
	}

	// 1. 显式文件写入工具结果或写入动作消息
	if isFileWriteTool(toolLower) {
		if isShortToolFailure(msg.Content) {
			return IRKindErrorTrace, path
		}
		return IRKindFileWrite, path
	}

	// 2. 显式文件读取工具结果
	if isFileReadTool(toolLower) {
		if isShortToolFailure(msg.Content) {
			return IRKindErrorTrace, path
		}
		if path == "" {
			path = "anon_read:" + shortHash(msg.Content)
		}
		return IRKindFileRead, path
	}

	// 3. 工具执行报错或测试运行失败栈（ErrorTrace）
	if role == "tool" || isExecOrTestTool(toolLower) {
		if isErrorTraceContent(msg) {
			res := toolLower
			if res == "" {
				res = "exec"
			}
			return IRKindErrorTrace, res
		}
		// 若为普通只读工具输出（如 grep / list_dir / cat）且体积较大，按只读快照跟踪以支持重复读消除
		if role == "tool" {
			if path != "" {
				return IRKindFileRead, path
			}
			return IRKindFileRead, fmt.Sprintf("tool:%s:%s", toolLower, shortHash(msg.Content))
		}
	}

	// 4. Assistant 侧发起的文件修改或思考推理
	if role == "assistant" {
		if looksLikeAssistantWriteCall(msg.Content) && path != "" {
			return IRKindFileWrite, path
		}
		return IRKindReasoning, path
	}

	// 5. User 消息（排除自动注入的报错堆栈回传）
	if role == "user" {
		if isErrorTraceContent(msg) && len(msg.Content) > 160 {
			return IRKindErrorTrace, "user_feedback_error"
		}
		return IRKindUserTurn, ""
	}

	return IRKindReasoning, path
}

func indexToolCallPaths(snap *schema.LLMSnapshot) map[string]string {
	out := make(map[string]string)
	if snap == nil {
		return out
	}
	for _, tc := range snap.ToolCalls {
		if tc.ID == "" {
			continue
		}
		if p := parsePathFromJSONOrText(tc.Arguments); p != "" {
			out[tc.ID] = p
		}
	}
	return out
}

func extractMessagePath(msg schema.Message, prevMsg *schema.Message, callIDToPath map[string]string) string {
	if msg.Meta != nil {
		for _, k := range []string{"path", "file", "filepath", "target"} {
			if v := strings.TrimSpace(msg.Meta[k]); v != "" {
				return normalizeResourcePath(v)
			}
		}
	}
	if msg.ToolCallID != "" {
		if p, ok := callIDToPath[msg.ToolCallID]; ok && p != "" {
			return p
		}
	}
	// 检查消息头部前 280 字节中的路径声明
	head := msg.Content
	if len(head) > 280 {
		head = head[:280]
	}
	if p := parsePathFromJSONOrText(head); p != "" {
		return p
	}
	if prevMsg != nil && strings.ToLower(prevMsg.Role) == "assistant" {
		prevHead := prevMsg.Content
		if len(prevHead) > 360 {
			prevHead = prevHead[:360]
		}
		if p := parsePathFromJSONOrText(prevHead); p != "" {
			return p
		}
	}
	return ""
}

func parsePathFromJSONOrText(s string) string {
	trimmed := strings.TrimSpace(s)
	if strings.HasPrefix(trimmed, "{") {
		var obj map[string]any
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil {
			for _, key := range []string{"path", "file", "filepath", "filename", "target"} {
				if val, ok := obj[key].(string); ok && val != "" {
					return normalizeResourcePath(val)
				}
			}
		}
	}
	if m := reFilePathHeader.FindStringSubmatch(s); len(m) >= 2 {
		return normalizeResourcePath(m[1])
	}
	if m := reGenericPath.FindStringSubmatch(s); len(m) >= 2 {
		return normalizeResourcePath(m[1])
	}
	return ""
}

func normalizeResourcePath(p string) string {
	p = strings.TrimSpace(p)
	p = strings.Trim(p, `"'`+"`")
	if p == "" {
		return ""
	}
	p = filepath.ToSlash(p)
	p = strings.TrimPrefix(p, "./")
	p = strings.TrimPrefix(p, "a/")
	p = strings.TrimPrefix(p, "b/")
	return p
}

func isFileReadTool(name string) bool {
	switch name {
	case "read_file", "readfile", "view_file", "cat_file", "cat", "open_file", "fs_read", "get_file", "get_file_contents":
		return true
	}
	return strings.Contains(name, "read_file") || strings.HasPrefix(name, "fs.read")
}

func isFileWriteTool(name string) bool {
	switch name {
	case "write_file", "writefile", "edit_file", "editfile", "apply_patch", "patch_file", "replace_in_file", "create_file", "save_file", "fs_write":
		return true
	}
	return strings.Contains(name, "write_file") || strings.Contains(name, "edit_file") || strings.HasPrefix(name, "fs.write")
}

func isExecOrTestTool(name string) bool {
	switch name {
	case "run_test", "run_tests", "go_test", "pytest", "npm_test", "bash", "sh", "shell", "exec", "run_command", "terminal":
		return true
	}
	return strings.Contains(name, "test") || strings.Contains(name, "exec")
}

func looksLikeAssistantWriteCall(content string) bool {
	lower := strings.ToLower(content)
	return (strings.Contains(lower, "write_file") || strings.Contains(lower, "edit_file") || strings.Contains(lower, "apply_patch")) &&
		(strings.Contains(lower, `"path"`) || strings.Contains(lower, "path=") || strings.Contains(lower, "updating "))
}

func isShortToolFailure(content string) bool {
	if len(content) > 260 {
		return false
	}
	lower := strings.ToLower(strings.TrimSpace(content))
	return strings.HasPrefix(lower, "error:") || strings.Contains(lower, "no such file") || strings.Contains(lower, "enoent")
}

func isErrorTraceContent(msg schema.Message) bool {
	if msg.Meta != nil && (msg.Meta["is_error"] == "true" || msg.Meta["status"] == "error" || msg.Meta["exit_code"] == "1") {
		return true
	}
	return reErrorSignature.MatchString(msg.Content)
}

func hasVolatileEntropy(text string) bool {
	return reIRTimestamp.MatchString(text) ||
		reIRUUID.MatchString(text) ||
		reIREpochLine.MatchString(text) ||
		reIRNonceLine.MatchString(text)
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:6])
}

func compactPreview(s string, maxBytes int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= maxBytes {
		return s
	}
	if maxBytes < 8 {
		return s[:maxBytes]
	}
	return kvcache.ExtractUTF8Snippet(s, 16, maxBytes) + "..."
}
