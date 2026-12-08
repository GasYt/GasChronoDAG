// Package main 实现 ChronoDAG WebAssembly 桥接内核（编译目标：GOOS=js GOARCH=wasm）。
// 本文件保持纯可移植 Go 实现（无 syscall/js 依赖），便于在原生环境执行全链路单测与竞态检测。
package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/chronodag/chronodag/internal/atrace"
	"github.com/chronodag/chronodag/internal/bisect"
	"github.com/chronodag/chronodag/internal/cas"
	"github.com/chronodag/chronodag/internal/compiler"
	"github.com/chronodag/chronodag/internal/dag"
	"github.com/chronodag/chronodag/internal/kvcache"
	"github.com/chronodag/chronodag/internal/merkle"
	"github.com/chronodag/chronodag/pkg/schema"
)

// apiResponse 统一封装所有 window.ChronoDAG 同步桥接方法的标准 JSON 返回信封。
type apiResponse struct {
	OK    bool   `json:"ok"`
	Data  any    `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
}

// CapsuleOverview 对应 loadCapsule 返回的胶囊摘要元数据。
type CapsuleOverview struct {
	ID            string                    `json:"id"`
	Name          string                    `json:"name"`
	Description   string                    `json:"description"`
	Version       string                    `json:"version"`
	CreatedAt     time.Time                 `json:"createdAt"`
	RootNodeID    string                    `json:"rootNodeID"`
	DefaultBranch string                    `json:"defaultBranch"`
	Branches      []string                  `json:"branches"`
	BranchMap     map[string]*schema.Branch `json:"branchMap"`
	NodeCount     int                       `json:"nodeCount"`
	TotalCostUSD  float64                   `json:"totalCostUSD"`
}

// DAGView 对应 getDAG 与 forkBranch 返回的完整分支、节点拓扑与按节点索引的 Merkle 文件树。
type DAGView struct {
	ID            string                           `json:"id"`
	Name          string                           `json:"name"`
	Description   string                           `json:"description"`
	CreatedAt     time.Time                        `json:"createdAt"`
	RootNodeID    string                           `json:"rootNodeID"`
	DefaultBranch string                           `json:"defaultBranch"`
	Branches      map[string]*schema.Branch        `json:"branches"`
	Nodes         map[string]*schema.ExecutionNode `json:"nodes"`
	FSTrees       map[string][]merkle.FlatFileEntry `json:"fsTrees"`
}

type loadedCapsule struct {
	capsule *schema.Capsule
	store   *cas.MemoryStore
	engine  *dag.Engine
}

// Bridge 维护 WASM 实例内已加载的时空胶囊注册表，对外暴露 7 个纯 JSON 同步方法。
type Bridge struct {
	mu       sync.RWMutex
	sessions map[string]*loadedCapsule
}

// NewBridge 初始化一个空的 ChronoDAG 桥接注册表。
func NewBridge() *Bridge {
	return &Bridge{
		sessions: make(map[string]*loadedCapsule),
	}
}

func marshalOK(data any) string {
	b, err := json.Marshal(apiResponse{OK: true, Data: data})
	if err != nil {
		return marshalErr(fmt.Sprintf("marshal response failed: %v", err))
	}
	return string(b)
}

func marshalErr(msg string) string {
	b, _ := json.Marshal(apiResponse{OK: false, Error: msg})
	return string(b)
}

func safeCall(fn func() (any, error)) (result string) {
	defer func() {
		if r := recover(); r != nil {
			result = marshalErr(fmt.Sprintf("internal panic recovered: %v", r))
		}
	}()
	data, err := fn()
	if err != nil {
		return marshalErr(err.Error())
	}
	return marshalOK(data)
}

func (b *Bridge) getSession(capsuleID string) (*loadedCapsule, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	sess, ok := b.sessions[capsuleID]
	if !ok || sess == nil {
		return nil, fmt.Errorf("capsule %q is not loaded", capsuleID)
	}
	return sess, nil
}

// LoadCapsule 解码 Base64 编码的 .atrace 二进制胶囊，校验 SHA-256 完整性并注册至内存态。
func (b *Bridge) LoadCapsule(base64Atrace string) string {
	return safeCall(func() (any, error) {
		cleaned := strings.TrimSpace(base64Atrace)
		if idx := strings.Index(cleaned, ","); idx >= 0 && strings.HasPrefix(cleaned, "data:") {
			cleaned = cleaned[idx+1:]
		}
		// 兼容可能包含换行的 Base64 文本
		cleaned = strings.ReplaceAll(cleaned, "\r", "")
		cleaned = strings.ReplaceAll(cleaned, "\n", "")
		if cleaned == "" {
			return nil, fmt.Errorf("base64Atrace is empty")
		}

		rawBytes, err := base64.StdEncoding.DecodeString(cleaned)
		if err != nil {
			// 兜底尝试 RawStdEncoding（无末尾 '=' 填充）
			rawBytes, err = base64.RawStdEncoding.DecodeString(cleaned)
			if err != nil {
				return nil, fmt.Errorf("invalid base64 payload: %w", err)
			}
		}

		capObj, err := atrace.Decode(rawBytes)
		if err != nil {
			return nil, fmt.Errorf("atrace decode failed: %w", err)
		}

		store, err := cas.NewMemoryStoreFromBlobs(capObj.Blobs, false)
		if err != nil {
			return nil, fmt.Errorf("cas store init failed: %w", err)
		}
		eng, err := dag.NewEngine(capObj)
		if err != nil {
			return nil, fmt.Errorf("dag engine init failed: %w", err)
		}

		b.mu.Lock()
		b.sessions[capObj.ID] = &loadedCapsule{
			capsule: capObj,
			store:   store,
			engine:  eng,
		}
		b.mu.Unlock()

		branchNames := make([]string, 0, len(capObj.Branches))
		for name := range capObj.Branches {
			branchNames = append(branchNames, name)
		}
		sort.Strings(branchNames)

		return CapsuleOverview{
			ID:            capObj.ID,
			Name:          capObj.Name,
			Description:   capObj.Description,
			Version:       capObj.Version,
			CreatedAt:     capObj.CreatedAt,
			RootNodeID:    capObj.RootNodeID,
			DefaultBranch: capObj.DefaultBranch,
			Branches:      branchNames,
			BranchMap:     capObj.Branches,
			NodeCount:     len(capObj.Nodes),
			TotalCostUSD:  capObj.TotalCostUSD(),
		}, nil
	})
}

// GetDAG 返回指定胶囊的完整平行宇宙分支、执行节点与各节点对应的 Merkle 文件树索引。
func (b *Bridge) GetDAG(capsuleID string) string {
	return safeCall(func() (any, error) {
		sess, err := b.getSession(capsuleID)
		if err != nil {
			return nil, err
		}
		return b.buildDAGView(sess), nil
	})
}

func (b *Bridge) buildDAGView(sess *loadedCapsule) DAGView {
	b.mu.RLock()
	defer b.mu.RUnlock()

	capObj := sess.capsule
	fsTrees := make(map[string][]merkle.FlatFileEntry, len(capObj.Nodes))
	flatCache := make(map[string][]merkle.FlatFileEntry)

	for nodeID, node := range capObj.Nodes {
		if node == nil || node.FSTreeHash == "" {
			continue
		}
		if cached, ok := flatCache[node.FSTreeHash]; ok {
			fsTrees[nodeID] = cached
			continue
		}
		files, err := merkle.FlattenFiles(sess.store, node.FSTreeHash)
		if err != nil {
			continue
		}
		if files == nil {
			files = []merkle.FlatFileEntry{}
		}
		flatCache[node.FSTreeHash] = files
		fsTrees[nodeID] = files
	}

	return DAGView{
		ID:            capObj.ID,
		Name:          capObj.Name,
		Description:   capObj.Description,
		CreatedAt:     capObj.CreatedAt,
		RootNodeID:    capObj.RootNodeID,
		DefaultBranch: capObj.DefaultBranch,
		Branches:      capObj.Branches,
		Nodes:         capObj.Nodes,
		FSTrees:       fsTrees,
	}
}

// DiffFS 计算胶囊内任意两个节点工作区 Merkle 文件树之间的精确行级 Unified Diff 列表。
func (b *Bridge) DiffFS(capsuleID, nodeA, nodeB string) string {
	return safeCall(func() (any, error) {
		sess, err := b.getSession(capsuleID)
		if err != nil {
			return nil, err
		}

		b.mu.RLock()
		defer b.mu.RUnlock()

		var hashA, hashB string
		if nodeA != "" && nodeA != "empty" && nodeA != "none" {
			na, ok := sess.capsule.Nodes[nodeA]
			if !ok || na == nil {
				return nil, fmt.Errorf("nodeA %q not found in capsule %q", nodeA, capsuleID)
			}
			hashA = na.FSTreeHash
		}
		if nodeB != "" && nodeB != "empty" && nodeB != "none" {
			nb, ok := sess.capsule.Nodes[nodeB]
			if !ok || nb == nil {
				return nil, fmt.Errorf("nodeB %q not found in capsule %q", nodeB, capsuleID)
			}
			hashB = nb.FSTreeHash
		}

		diffs, err := merkle.DiffTrees(sess.store, hashA, hashB)
		if err != nil {
			return nil, fmt.Errorf("merkle diff failed: %w", err)
		}
		if diffs == nil {
			diffs = []schema.FSDiffEntry{}
		}
		return diffs, nil
	})
}

// AnalyzeKVCache 对指定分支在给定后端策略（anthropic/openai/gemini/vllm）下执行 Radix 前缀树剖析。
func (b *Bridge) AnalyzeKVCache(capsuleID, branch, backend string) string {
	return safeCall(func() (any, error) {
		sess, err := b.getSession(capsuleID)
		if err != nil {
			return nil, err
		}
		b.mu.RLock()
		defer b.mu.RUnlock()
		return kvcache.AnalyzeBranch(sess.capsule, branch, backend)
	})
}

// CompileContext 对指定分支运行 O0/O1/O2/O3 上下文编译并返回完整对比指标、Diff、编译后消息与 IR 依赖图。
func (b *Bridge) CompileContext(capsuleID, branch, optLevel, backend string) string {
	return safeCall(func() (any, error) {
		sess, err := b.getSession(capsuleID)
		if err != nil {
			return nil, err
		}
		b.mu.RLock()
		defer b.mu.RUnlock()
		return compiler.CompileBranch(sess.capsule, branch, optLevel, backend)
	})
}

// RunCausalBisect 在失败分支上执行两阶段因果二分（Temporal Binary Search + ddmin + CRS 排名）。
func (b *Bridge) RunCausalBisect(capsuleID, failedBranch string) string {
	return safeCall(func() (any, error) {
		sess, err := b.getSession(capsuleID)
		if err != nil {
			return nil, err
		}
		b.mu.RLock()
		defer b.mu.RUnlock()
		return bisect.Run(sess.capsule, failedBranch, nil)
	})
}

// ForkBranch 从任意历史节点施加反事实变异分叉新平行宇宙，并返回更新后的完整 DAG 视图。
func (b *Bridge) ForkBranch(capsuleID, fromNodeID, newBranchName, mutationJSON string) string {
	return safeCall(func() (any, error) {
		sess, err := b.getSession(capsuleID)
		if err != nil {
			return nil, err
		}

		var mut *schema.MutationSpec
		trimmedMut := strings.TrimSpace(mutationJSON)
		if trimmedMut != "" && trimmedMut != "null" && trimmedMut != "{}" {
			var parsed schema.MutationSpec
			if err := json.Unmarshal([]byte(trimmedMut), &parsed); err != nil {
				return nil, fmt.Errorf("invalid mutationJson: %w", err)
			}
			mut = &parsed
		}

		b.mu.Lock()
		_, createdNodes, err := sess.engine.ForkWithCounterfactual(fromNodeID, newBranchName, mut)
		if err != nil {
			b.mu.Unlock()
			return nil, err
		}

		// 若反事实干预类型为 context_compile，对新分支派生出的 LLM 节点真实执行 ContextCC 编译优化
		if mut != nil && mut.Kind == schema.MutationContextCompile {
			optLevel := mut.After
			if optLevel == "" {
				optLevel = compiler.OptLevelO2
			}
			for _, cn := range createdNodes {
				liveNode, ok := sess.capsule.Nodes[cn.ID]
				if !ok || liveNode == nil || liveNode.LLM == nil {
					continue
				}
				compiledSnap, _, _, _ := compiler.CompileSnapshot(liveNode.LLM, liveNode.Step, optLevel)
				if compiledSnap != nil {
					liveNode.LLM = compiledSnap
					liveNode.LLM.InputTokens = kvcache.CountTokens(kvcache.SerializeSnapshot(compiledSnap).RawText)
				}
			}
		}
		b.mu.Unlock()

		return b.buildDAGView(sess), nil
	})
}
