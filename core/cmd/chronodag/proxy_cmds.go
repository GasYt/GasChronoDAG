package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/chronodag/chronodag/internal/atrace"
	"github.com/chronodag/chronodag/internal/cas"
	"github.com/chronodag/chronodag/internal/dag"
	"github.com/chronodag/chronodag/internal/merkle"
	"github.com/chronodag/chronodag/internal/proxy"
	"github.com/chronodag/chronodag/pkg/schema"
)

// makeWorkspaceSnapshotHook 返回绑定至本地工作区的 OnNodeRecorded 钩子及独立内存 CAS：
// 钩子仅负责抓取分层 Merkle 快照并设置 node.FSTreeHash，绝不回调 proxySrv.Capsule()，
// 从根源彻底避免 proxy 持锁回调导致的互斥锁重入死锁；所有快照 Blobs 在请求返回后或落盘时统一合并。
func makeWorkspaceSnapshotHook(workspaceDir string) (proxy.OnNodeRecordedHook, *cas.MemoryStore) {
	if strings.TrimSpace(workspaceDir) == "" {
		return nil, nil
	}
	memCAS := cas.NewMemoryStore(false)
	var mu sync.Mutex
	hook := func(node *schema.ExecutionNode) {
		if node == nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		treeHash, err := merkle.SnapshotDir(memCAS, workspaceDir)
		if err != nil {
			return
		}
		node.FSTreeHash = treeHash
	}
	return hook, memCAS
}

// mergeCASBlobsIntoCapsule 将独立工作区快照 CAS 中累积的全部 Blob 安全合并至胶囊对象池。
func mergeCASBlobsIntoCapsule(capObj *schema.Capsule, memCAS *cas.MemoryStore) {
	if capObj == nil || memCAS == nil {
		return
	}
	blobs, err := memCAS.ExportBlobs()
	if err != nil || len(blobs) == 0 {
		return
	}
	if capObj.Blobs == nil {
		capObj.Blobs = make(map[string][]byte, len(blobs))
	}
	for k, v := range blobs {
		if _, exists := capObj.Blobs[k]; !exists {
			capObj.Blobs[k] = v
		}
	}
}

// runProxyDaemon 启动带 /__chronodag/flush 与 /__chronodag/shutdown 控制端点的代理服务，
// 在每次请求完全结束后同步增量持久化，并确保收到停服请求或 OS 信号时安全原子落盘 .atrace 文件。
func runProxyDaemon(
	listenAddr string,
	proxySrv *proxy.Server,
	memCAS *cas.MemoryStore,
	savePath string,
	stdout, stderr io.Writer,
) error {
	var saveMu sync.Mutex
	flushCapsule := func() error {
		if strings.TrimSpace(savePath) == "" {
			return nil
		}
		saveMu.Lock()
		defer saveMu.Unlock()
		capObj := proxySrv.Capsule()
		mergeCASBlobsIntoCapsule(capObj, memCAS)
		return atrace.SaveFile(savePath, capObj)
	}

	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", listenAddr, err)
	}

	shutdownCh := make(chan struct{})
	var closeOnce sync.Once
	triggerShutdown := func() {
		closeOnce.Do(func() {
			close(shutdownCh)
		})
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/__chronodag/flush":
			if err := flushCapsule(); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":    true,
				"saved": savePath,
				"steps": proxySrv.StepCount(),
			})
			return
		case "/__chronodag/shutdown":
			if err := flushCapsule(); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":    true,
				"saved": savePath,
				"steps": proxySrv.StepCount(),
			})
			go func() {
				time.Sleep(25 * time.Millisecond)
				triggerShutdown()
			}()
			return
		default:
			proxySrv.ServeHTTP(w, r)
			// proxySrv.ServeHTTP 已返回且内部锁已完全释放、新节点与 wire Blob 均已入库，此处安全增量落盘
			if savePath != "" && !strings.HasPrefix(r.URL.Path, "/__chronodag/") {
				_ = flushCapsule()
			}
		}
	})

	httpSrv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 30 * time.Second,
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	errCh := make(chan error, 1)
	go func() {
		fmt.Fprintf(stdout, "ChronoDAG proxy listening on http://%s\n", ln.Addr().String())
		if serveErr := httpSrv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
		close(errCh)
	}()

	select {
	case <-sigCh:
	case <-shutdownCh:
	case serveErr := <-errCh:
		if serveErr != nil {
			return serveErr
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)

	if err := flushCapsule(); err != nil {
		fmt.Fprintf(stderr, "warning: failed to flush capsule to %s: %v\n", savePath, err)
		return err
	}
	return nil
}

func cmdServe(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	modeStr := fs.String("mode", "record", "proxy mode: record | replay | fork")
	listen := fs.String("listen", "127.0.0.1:8787", "TCP listen address")
	upstream := fs.String("upstream", "", "upstream LLM API base URL (required for record/fork)")
	outPath := fs.String("out", "", "output .atrace capsule file path")
	inPath := fs.String("in", "", "input .atrace capsule file path (for replay/fork)")
	branch := fs.String("branch", "main", "target branch name")
	newBranch := fs.String("new-branch", "", "new branch name when mode=fork")
	workspace := fs.String("workspace", "", "optional workspace directory for Merkle snapshots")
	fromNode := fs.String("from", "", "fork anchor node ID (mode=fork)")
	forkAtStep := fs.Int("fork-step", 0, "optional 1-based step number to fork at")
	mutJSON := fs.String("mutation", "", "optional JSON-encoded MutationSpec")
	if err := fs.Parse(reorderFlags(args, nil)); err != nil {
		return err
	}

	var mode proxy.ProxyMode
	switch strings.ToLower(strings.TrimSpace(*modeStr)) {
	case "record":
		mode = proxy.ModeRecord
	case "replay":
		mode = proxy.ModeReplay
	case "fork":
		mode = proxy.ModeFork
	default:
		return fmt.Errorf("unsupported -mode %q (expected record|replay|fork)", *modeStr)
	}

	var baseCap *schema.Capsule
	loadCandidate := *inPath
	if loadCandidate == "" && fs.NArg() > 0 {
		loadCandidate = fs.Arg(0)
	}
	if loadCandidate == "" && (mode == proxy.ModeReplay || mode == proxy.ModeFork) && *outPath != "" {
		if _, err := os.Stat(*outPath); err == nil {
			loadCandidate = *outPath
		}
	}
	if loadCandidate != "" {
		loaded, err := atrace.LoadFile(loadCandidate)
		if err != nil {
			return err
		}
		baseCap = loaded
	}

	var mut *schema.MutationSpec
	if strings.TrimSpace(*mutJSON) != "" {
		var m schema.MutationSpec
		if err := json.Unmarshal([]byte(*mutJSON), &m); err != nil {
			return fmt.Errorf("invalid -mutation json: %w", err)
		}
		mut = &m
	}

	srcBranch := *branch
	forkBranchName := *newBranch
	if mode == proxy.ModeFork && baseCap != nil {
		// 若用户仅传 -branch 作为新分支名（且原胶囊不存在该分支），则默认以胶囊默认分支为父分支
		if forkBranchName == "" {
			if _, exists := baseCap.Branches[srcBranch]; !exists && srcBranch != "" {
				forkBranchName = srcBranch
				srcBranch = baseCap.DefaultBranch
			} else {
				forkBranchName = fmt.Sprintf("fork-%d", time.Now().Unix()%10000)
			}
		}
	}

	hook, memCAS := makeWorkspaceSnapshotHook(*workspace)

	saveTarget := *outPath
	if mode == proxy.ModeReplay {
		saveTarget = ""
	}

	proxySrv, err := proxy.NewServer(proxy.Config{
		Mode:           mode,
		UpstreamURL:    *upstream,
		Capsule:        baseCap,
		BranchName:     srcBranch,
		ForkFromNodeID: *fromNode,
		ForkAtStep:     *forkAtStep,
		NewBranchName:  forkBranchName,
		Mutation:       mut,
		OnNodeRecorded: hook,
	})
	if err != nil {
		return err
	}

	return runProxyDaemon(*listen, proxySrv, memCAS, saveTarget, stdout, stderr)
}

func cmdReplay(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("replay", flag.ContinueOnError)
	listen := fs.String("listen", "", "if set, start zero-token deterministic replay proxy on this address")
	branch := fs.String("branch", "", "branch name to replay")
	workspace := fs.String("workspace", "", "workspace directory to materialize snapshot into")
	materializeNode := fs.String("materialize", "", "optional node ID whose Merkle snapshot should be materialized to -workspace")
	asJSON := fs.Bool("json", false, "output offline timeline replay as JSON")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"json": true})); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("usage: chronodag replay [-listen 127.0.0.1:8787] [-branch main] [-workspace dir -materialize nodeID] <capsule.atrace>")
	}

	cap, err := atrace.LoadFile(fs.Arg(0))
	if err != nil {
		return err
	}

	targetBranch := *branch
	if targetBranch == "" {
		targetBranch = cap.DefaultBranch
	}

	// 1. 若指定 -materialize，安全回滚工作区至该历史节点
	if *materializeNode != "" {
		if strings.TrimSpace(*workspace) == "" {
			return errors.New("replay -materialize requires -workspace <dir>")
		}
		node, ok := cap.Nodes[*materializeNode]
		if !ok || node == nil {
			return fmt.Errorf("node %q not found in capsule", *materializeNode)
		}
		store, err := cas.NewMemoryStoreFromBlobs(cap.Blobs, false)
		if err != nil {
			return err
		}
		if err := merkle.Materialize(store, node.FSTreeHash, *workspace); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Materialized workspace %s to node %s (step %d, tree=%s)\n",
			*workspace, node.ID, node.Step, node.FSTreeHash[:minInt(12, len(node.FSTreeHash))])
		if *listen == "" {
			return nil
		}
	}

	// 2. 若指定 -listen，启动零 Token 离线确定性回放代理
	if strings.TrimSpace(*listen) != "" {
		proxySrv, err := proxy.NewServer(proxy.Config{
			Mode:       proxy.ModeReplay,
			Capsule:    cap,
			BranchName: targetBranch,
		})
		if err != nil {
			return err
		}
		return runProxyDaemon(*listen, proxySrv, nil, "", stdout, stderr)
	}

	// 3. 默认打印离线确定性时间线回放摘要
	tl, err := dag.Timeline(cap, targetBranch)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, map[string]any{
			"capsuleID": cap.ID,
			"branch":    targetBranch,
			"steps":     tl,
		})
	}
	fmt.Fprintf(stdout, "Offline Deterministic Replay | Capsule: %s | Branch: %s (%d steps)\n", cap.ID, targetBranch, len(tl))
	fmt.Fprintln(stdout, strings.Repeat("-", 84))
	for _, n := range tl {
		extra := ""
		if n.LLM != nil {
			extra = fmt.Sprintf(" [LLM %s in=%d out=%d $%.5f]", n.LLM.Model, n.LLM.InputTokens, n.LLM.OutputTokens, n.LLM.CostUSD)
		} else if n.Assertion != nil {
			st := "PASS"
			if !n.Assertion.Passed {
				st = "FAIL"
			}
			extra = fmt.Sprintf(" [ASSERT %s exit=%d]", st, n.Assertion.ExitCode)
		}
		fmt.Fprintf(stdout, "  Step %02d | %-14s | %-13s | %s%s\n", n.Step, n.ID, n.Kind, n.Label, extra)
	}
	return nil
}

func cmdWrap(args []string, stdout, stderr io.Writer) error {
	// 按 "--" 拆分 chronodag 自身 flags 与被包裹的目标命令
	dashIdx := -1
	for i, a := range args {
		if a == "--" {
			dashIdx = i
			break
		}
	}
	var flagArgs, cmdArgs []string
	if dashIdx >= 0 {
		flagArgs = args[:dashIdx]
		cmdArgs = args[dashIdx+1:]
	} else {
		flagArgs = args
	}

	fs := flag.NewFlagSet("wrap", flag.ContinueOnError)
	hostFlag := fs.String("host", "auto", "target host/provider profile (auto|codex|claude|deepseek|gemini|openai)")
	upstream := fs.String("upstream", "", "upstream LLM API base URL (auto-filled from -host if omitted)")
	outPath := fs.String("out", "session.atrace", "output .atrace capsule file path")
	branch := fs.String("branch", "main", "recording branch name")
	workspace := fs.String("workspace", ".", "workspace directory to snapshot with Merkle tree")
	listen := fs.String("listen", "127.0.0.1:0", "local proxy bind address")
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	if len(cmdArgs) == 0 {
		cmdArgs = fs.Args()
	}
	if len(cmdArgs) == 0 {
		return errors.New("usage: chronodag wrap [-host auto|codex|claude|deepseek|gemini|openai] [-upstream <url>] [-out trace.atrace] [-workspace .] -- <command> [args...]")
	}

	resolvedHost, resolvedUpstream, err := resolveWrapHostAndUpstream(*hostFlag, *upstream, cmdArgs)
	if err != nil {
		return err
	}

	hook, memCAS := makeWorkspaceSnapshotHook(*workspace)

	proxySrv, err := proxy.NewServer(proxy.Config{
		Mode:           proxy.ModeRecord,
		UpstreamURL:    resolvedUpstream,
		BranchName:     *branch,
		OnNodeRecorded: hook,
	})
	if err != nil {
		return err
	}

	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return fmt.Errorf("wrap proxy listen: %w", err)
	}
	httpSrv := &http.Server{Handler: proxySrv, ReadHeaderTimeout: 30 * time.Second}
	go func() {
		_ = httpSrv.Serve(ln)
	}()

	proxyURL := "http://" + ln.Addr().String()

	// 启动前捕获初始工作区 Checkpoint
	eng, err := dag.NewEngine(proxySrv.Capsule())
	if err != nil {
		_ = httpSrv.Close()
		return err
	}
	initStore := cas.NewMemoryStore(false)
	if initTree, err := merkle.SnapshotDir(initStore, *workspace); err == nil {
		mergeCASBlobsIntoCapsule(proxySrv.Capsule(), initStore)
		_, _ = eng.AppendNode(*branch, &schema.ExecutionNode{
			ID:         "wrap-init",
			Kind:       schema.NodeKindFSCheckpoint,
			Label:      "Workspace snapshot before wrapped command",
			FSTreeHash: initTree,
		})
	}

	// 执行被包裹子进程并自动注入透明代理环境变量
	child := exec.Command(cmdArgs[0], cmdArgs[1:]...)
	child.Dir = *workspace
	child.Stdout = stdout
	child.Stderr = stderr
	child.Stdin = os.Stdin
	child.Env = append(os.Environ(), buildWrapProxyEnv(proxyURL, resolvedHost, resolvedUpstream)...)

	runErr := child.Run()
	exitCode := 0
	if runErr != nil {
		var ee *exec.ExitError
		if errors.As(runErr, &ee) {
			exitCode = ee.ExitCode()
		} else {
			exitCode = 1
		}
	}

	// 先关闭代理服务再统一合并快照 Blobs 并保存 .atrace，保证无并发写竞争
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)

	capObj := proxySrv.Capsule()
	mergeCASBlobsIntoCapsule(capObj, memCAS)

	finalTree := ""
	if ft, sErr := merkle.SnapshotDir(initStore, *workspace); sErr == nil {
		finalTree = ft
		mergeCASBlobsIntoCapsule(capObj, initStore)
	}
	_, _ = eng.AppendNode(*branch, &schema.ExecutionNode{
		ID:         fmt.Sprintf("wrap-assert-%d", len(capObj.Nodes)+1),
		Kind:       schema.NodeKindAssertion,
		Label:      "Wrapped command exit status",
		FSTreeHash: finalTree,
		Assertion: &schema.AssertionResult{
			Command:  strings.Join(cmdArgs, " "),
			ExitCode: exitCode,
			Passed:   exitCode == 0,
			Output:   fmt.Sprintf("Command exited with code %d", exitCode),
		},
	})

	if err := atrace.SaveFile(*outPath, capObj); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "ChronoDAG recorded capsule -> %s (%d nodes)\n", *outPath, len(capObj.Nodes))
	return runErr
}

func resolveWrapHostAndUpstream(hostRaw, explicitUpstream string, cmdArgs []string) (string, string, error) {
	h := strings.ToLower(strings.TrimSpace(hostRaw))
	if h == "" {
		h = "auto"
	}

	detectAuto := func() string {
		joined := strings.ToLower(strings.Join(cmdArgs, " "))
		switch {
		case strings.Contains(joined, "claude"):
			return "claude"
		case strings.Contains(joined, "deepseek"):
			return "deepseek"
		case strings.Contains(joined, "gemini"):
			return "gemini"
		case strings.Contains(joined, "codex"):
			return "codex"
		}
		switch {
		case os.Getenv("DEEPSEEK_API_KEY") != "":
			return "deepseek"
		case os.Getenv("ANTHROPIC_API_KEY") != "":
			return "claude"
		case os.Getenv("GEMINI_API_KEY") != "" || os.Getenv("GOOGLE_API_KEY") != "":
			return "gemini"
		default:
			return "openai"
		}
	}

	if h == "auto" {
		h = detectAuto()
	}

	var defaultUpstream string
	switch h {
	case "codex", "openai":
		defaultUpstream = "https://api.openai.com"
	case "claude", "claude-code", "anthropic":
		h = "claude"
		defaultUpstream = "https://api.anthropic.com"
	case "deepseek":
		defaultUpstream = "https://api.deepseek.com"
	case "gemini":
		defaultUpstream = "https://generativelanguage.googleapis.com"
	default:
		return "", "", fmt.Errorf("unsupported -host %q (expected auto|codex|claude|deepseek|gemini|openai)", hostRaw)
	}

	up := strings.TrimSpace(explicitUpstream)
	if up == "" {
		up = defaultUpstream
	}
	return h, up, nil
}

func buildWrapProxyEnv(proxyURL, resolvedHost, upstreamURL string) []string {
	env := []string{
		"CHRONODAG_PROXY_URL=" + proxyURL,
		"CHRONODAG_HOST=" + resolvedHost,
		"CHRONODAG_UPSTREAM_URL=" + upstreamURL,
		"OPENAI_BASE_URL=" + proxyURL + "/v1",
		"OPENAI_API_BASE=" + proxyURL + "/v1",
		"ANTHROPIC_BASE_URL=" + proxyURL,
		"DEEPSEEK_BASE_URL=" + proxyURL + "/v1",
		"GEMINI_API_BASE_URL=" + proxyURL,
		"GEMINI_BASE_URL=" + proxyURL,
		"GOOGLE_GEMINI_BASE_URL=" + proxyURL,
	}
	return env
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
