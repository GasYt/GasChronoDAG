// Command chronodag 是 ChronoDAG 时空执行引擎与上下文编译器的统一原生 CLI 入口，
// 提供 wrap / replay / fork / bisect / xray / compile / diff / serve / demo 九大核心子命令。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/chronodag/chronodag/examples/fixtures"
	"github.com/chronodag/chronodag/internal/atrace"
	"github.com/chronodag/chronodag/internal/bisect"
	"github.com/chronodag/chronodag/internal/cas"
	"github.com/chronodag/chronodag/internal/compiler"
	"github.com/chronodag/chronodag/internal/dag"
	"github.com/chronodag/chronodag/internal/kvcache"
	"github.com/chronodag/chronodag/internal/merkle"
	"github.com/chronodag/chronodag/pkg/schema"
)

const cliVersion = "0.2.0"

func main() {
	if err := runCLIWithIO(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func runCLI(args []string, stdout, stderr io.Writer) error {
	return runCLIWithIO(args, os.Stdin, stdout, stderr)
}

func runCLIWithIO(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		printUsage(stdout)
		return nil
	}
	if args[0] == "-v" || args[0] == "--version" || args[0] == "version" {
		fmt.Fprintf(stdout, "chronodag v%s (%s/%s)\n", cliVersion, runtime.GOOS, runtime.GOARCH)
		return nil
	}

	sub := args[0]
	subArgs := args[1:]

	switch sub {
	case "demo":
		return cmdDemo(subArgs, stdout)
	case "xray":
		return cmdXRay(subArgs, stdout)
	case "compile":
		return cmdCompile(subArgs, stdout)
	case "bisect":
		return cmdBisect(subArgs, stdout)
	case "diff":
		return cmdDiff(subArgs, stdout)
	case "fork":
		return cmdFork(subArgs, stdout)
	case "serve":
		return cmdServe(subArgs, stdout, stderr)
	case "replay":
		return cmdReplay(subArgs, stdout, stderr)
	case "wrap":
		return cmdWrap(subArgs, stdout, stderr)
	case "mcp-serve":
		return cmdMCPServe(subArgs, stdin, stdout, stderr)
	case "install":
		return cmdInstall(subArgs, stdout)
	case "uninstall":
		return cmdUninstall(subArgs, stdout)
	default:
		printUsage(stderr)
		return fmt.Errorf("unknown subcommand %q", sub)
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `ChronoDAG — Deterministic Time-Travel Engine & Context Compiler for AI Agents

Usage:
  chronodag <command> [flags] [arguments]

Commands:
  demo      Generate built-in real-world incident .atrace capsules & run quick diagnostics
  xray      Analyze KV-Cache prefix hit rate, byte-level bust forensics, and wasted cost/TTFT
  compile   Compile agent context (-O0|-O1|-O2|-O3) with ContextCC and report token/cost savings
  bisect    Run two-stage Causal Bisect (Temporal O(log N) + Context ddmin + CRS ranking)
  diff      Compare two Merkle snapshots (-from/-to node IDs) or two parallel universe branches
  fork      Fork a new counterfactual parallel universe branch from any historical node
  wrap      Run any agent command behind transparent HTTP/SSE recording proxy + Merkle snapshots
  replay    Start zero-token deterministic replay proxy or materialize a historical workspace tree
  serve     Start transparent HTTP/SSE proxy server (record|replay|fork) with graceful flush API
  mcp-serve Start native stdio JSON-RPC 2.0 MCP server exposing all 8 ChronoDAG tools
  install   Auto-deploy ChronoDAG MCP plugin/config to Antigravity, Codex, Claude, Cursor, DeepSeek, etc.
  uninstall Cleanly remove ChronoDAG plugin/config from target host(s) while preserving user settings`)
}

// reorderFlags 允许用户将位置参数（如 capsule.atrace）写在 flags 之前或之后，统一兼容标准 Go flag 解析。
func reorderFlags(args []string, boolFlags map[string]bool) []string {
	var flagsPart []string
	var posPart []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			posPart = append(posPart, args[i:]...)
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			flagsPart = append(flagsPart, a)
			name := strings.TrimLeft(a, "-")
			if strings.Contains(name, "=") {
				continue
			}
			if !boolFlags[name] && i+1 < len(args) {
				i++
				flagsPart = append(flagsPart, args[i])
			}
		} else {
			posPart = append(posPart, a)
		}
	}
	return append(flagsPart, posPart...)
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func cmdDemo(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("demo", flag.ContinueOnError)
	outDir := fs.String("out", "", "optional output directory to emit the 3 built-in .atrace capsules")
	asJSON := fs.Bool("json", false, "output structured JSON summary")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"json": true})); err != nil {
		return err
	}

	type demoEntry struct {
		Filename        string  `json:"filename"`
		ID              string  `json:"id"`
		Branches        int     `json:"branches"`
		MainSteps       int     `json:"mainSteps"`
		CulpritStep     int     `json:"culpritStep"`
		BeforeHitRate   float64 `json:"beforeHitRate"`
		AfterO2HitRate  float64 `json:"afterO2HitRate"`
		O2TokenSavePct  float64 `json:"o2TokenSavePct"`
		O2CostSavePct   float64 `json:"o2CostSavePct"`
		EmittedPath     string  `json:"emittedPath,omitempty"`
	}

	var entries []demoEntry
	for _, spec := range fixtures.AllSpecs() {
		cap, err := spec.Build()
		if err != nil {
			return err
		}
		tl, err := dag.Timeline(cap, cap.DefaultBranch)
		if err != nil {
			return err
		}
		bRep, err := bisect.Run(cap, cap.DefaultBranch, nil)
		if err != nil {
			return err
		}
		cRep, err := compiler.CompileBranch(cap, cap.DefaultBranch, compiler.OptLevelO2, schema.ProviderAnthropic)
		if err != nil {
			return err
		}

		emitted := ""
		if *outDir != "" {
			dest := filepath.Join(*outDir, spec.Filename)
			if err := atrace.SaveFile(dest, cap); err != nil {
				return err
			}
			emitted = dest
		}

		entries = append(entries, demoEntry{
			Filename:       spec.Filename,
			ID:             cap.ID,
			Branches:       len(cap.Branches),
			MainSteps:      len(tl),
			CulpritStep:    bRep.CulpritStep,
			BeforeHitRate:  cRep.BeforeCacheHitRate,
			AfterO2HitRate: cRep.AfterCacheHitRate,
			O2TokenSavePct: cRep.ReductionPct,
			O2CostSavePct:  cRep.SavingsPct,
			EmittedPath:    emitted,
		})
	}

	if *asJSON {
		return writeJSON(stdout, map[string]any{"capsules": entries})
	}

	fmt.Fprintln(stdout, "ChronoDAG Built-in Incident Capsules Diagnostics:")
	fmt.Fprintln(stdout, strings.Repeat("-", 92))
	fmt.Fprintf(stdout, "%-28s %6s %8s %8s %15s %12s %11s\n",
		"CAPSULE", "STEPS", "BRANCHES", "CULPRIT", "KV HIT (O0->O2)", "TOK SAVED", "COST SAVED")
	for _, e := range entries {
		fmt.Fprintf(stdout, "%-28s %6d %8d %8s %6.1f%%->%5.1f%% %11.1f%% %10.1f%%\n",
			e.Filename, e.MainSteps, e.Branches, fmt.Sprintf("step %d", e.CulpritStep),
			e.BeforeHitRate*100, e.AfterO2HitRate*100, e.O2TokenSavePct, e.O2CostSavePct)
		if e.EmittedPath != "" {
			fmt.Fprintf(stdout, "  -> wrote %s\n", e.EmittedPath)
		}
	}
	return nil
}

func cmdXRay(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("xray", flag.ContinueOnError)
	branch := fs.String("branch", "", "branch name to analyze (defaults to capsule defaultBranch)")
	backend := fs.String("backend", schema.ProviderAnthropic, "KV-cache backend policy (anthropic|openai|gemini|deepseek|vllm)")
	asJSON := fs.Bool("json", false, "output structured JSON report")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"json": true})); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("usage: chronodag xray [-branch main] [-backend anthropic] [-json] <capsule.atrace>")
	}

	cap, err := atrace.LoadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	rep, err := kvcache.AnalyzeBranch(cap, *branch, *backend)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, rep)
	}

	fmt.Fprintf(stdout, "ChronoDAG KV-Cache X-Ray | Capsule: %s | Branch: %s | Backend: %s\n", rep.CapsuleID, rep.Branch, rep.Backend)
	fmt.Fprintln(stdout, strings.Repeat("-", 84))
	fmt.Fprintf(stdout, "LLM Steps       : %d\n", rep.TotalSteps)
	fmt.Fprintf(stdout, "Input Tokens    : %d (Hit: %d | Miss: %d)\n", rep.TotalInputTokens, rep.TotalHitTokens, rep.TotalMissTokens)
	fmt.Fprintf(stdout, "KV Hit Rate     : %.2f%%\n", rep.HitRate*100)
	fmt.Fprintf(stdout, "Total Cost      : $%.5f (Wasted: $%.5f)\n", rep.TotalCostUSD, rep.WastedUSD)
	fmt.Fprintf(stdout, "Extra TTFT      : %.1f ms\n", rep.ExtraTTFTMs)
	fmt.Fprintf(stdout, "Prefix Busts    : %d\n", len(rep.BustEvents))
	for i, b := range rep.BustEvents {
		if i >= 8 {
			fmt.Fprintf(stdout, "  ... and %d more bust event(s)\n", len(rep.BustEvents)-i)
			break
		}
		fmt.Fprintf(stdout, "  [Step %02d] %-20s byte=%-5d section=%-8s lost=%d tok wasted=$%.5f\n",
			b.Step, b.RootCause, b.DivergedByteOffset, b.CulpritSection, b.LostTokens, b.WastedUSD)
	}
	return nil
}

func cmdCompile(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("compile", flag.ContinueOnError)
	optO0 := fs.Bool("O0", false, "optimization level O0 (baseline)")
	optO1 := fs.Bool("O1", false, "optimization level O1 (CanonicalPrefixHoist)")
	optO2 := fs.Bool("O2", false, "optimization level O2 (CanonicalPrefixHoist + DeadReadElimination + FailedLoopFolding)")
	optO3 := fs.Bool("O3", false, "optimization level O3 (O2 + VirtualPageSwap)")
	optStr := fs.String("opt", "", "explicit optimization level (O0|O1|O2|O3)")
	branch := fs.String("branch", "", "branch name to compile")
	backend := fs.String("backend", schema.ProviderAnthropic, "KV-cache backend policy (anthropic|openai|gemini|deepseek|vllm)")
	asJSON := fs.Bool("json", false, "output structured JSON report")
	bools := map[string]bool{"O0": true, "O1": true, "O2": true, "O3": true, "json": true}
	if err := fs.Parse(reorderFlags(args, bools)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("usage: chronodag compile [-O0|-O1|-O2|-O3] [-branch main] [-backend anthropic] [-json] <capsule.atrace>")
	}

	level := compiler.OptLevelO2
	switch {
	case *optStr != "":
		level = compiler.NormalizeOptLevel(*optStr)
	case *optO3:
		level = compiler.OptLevelO3
	case *optO2:
		level = compiler.OptLevelO2
	case *optO1:
		level = compiler.OptLevelO1
	case *optO0:
		level = compiler.OptLevelO0
	}

	cap, err := atrace.LoadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	rep, err := compiler.CompileBranch(cap, *branch, level, *backend)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, rep)
	}

	fmt.Fprintf(stdout, "ChronoDAG ContextCC [%s] | Capsule: %s | Branch: %s | Backend: %s\n", rep.OptLevel, rep.CapsuleID, rep.Branch, rep.Backend)
	fmt.Fprintln(stdout, strings.Repeat("-", 84))
	fmt.Fprintf(stdout, "Passes Applied  : %s\n", strings.Join(rep.PassesApplied, ", "))
	fmt.Fprintf(stdout, "Total Tokens    : %d -> %d (Saved: %d / %.2f%%)\n", rep.BeforeTokens, rep.AfterTokens, rep.SavedTokens, rep.ReductionPct)
	fmt.Fprintf(stdout, "KV Hit Rate     : %.2f%% -> %.2f%%\n", rep.BeforeCacheHitRate*100, rep.AfterCacheHitRate*100)
	fmt.Fprintf(stdout, "Total Cost      : $%.5f -> $%.5f (Savings: %.2f%%)\n", rep.BeforeCostUSD, rep.AfterCostUSD, rep.SavingsPct)
	fmt.Fprintf(stdout, "TTFT Speedup    : %.2fx (%.1fms -> %.1fms)\n", rep.TTFTSpeedup, rep.BeforeTTFTMs, rep.AfterTTFTMs)
	fmt.Fprintf(stdout, "IR Graph        : %d nodes, %d edges, %d pass diffs, %d paged blocks\n",
		len(rep.IRNodes), len(rep.IREdges), len(rep.Diffs), len(rep.PageDirectory))
	return nil
}

func cmdBisect(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("bisect", flag.ContinueOnError)
	branch := fs.String("branch", "", "failed branch name to bisect")
	cmdStr := fs.String("cmd", "", "optional shell command executed against materialized workspace at each binary probe")
	asJSON := fs.Bool("json", false, "output structured JSON report")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"json": true})); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("usage: chronodag bisect [-branch main] [-cmd '<test command>'] [-json] <capsule.atrace>")
	}

	cap, err := atrace.LoadFile(fs.Arg(0))
	if err != nil {
		return err
	}

	var opts *bisect.Options
	if strings.TrimSpace(*cmdStr) != "" {
		store, err := cas.NewMemoryStoreFromBlobs(cap.Blobs, false)
		if err != nil {
			return err
		}
		sandboxDir, err := os.MkdirTemp("", "chronodag-bisect-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(sandboxDir)

		command := strings.TrimSpace(*cmdStr)
		opts = &bisect.Options{
			NodeOracle: func(tl []*schema.ExecutionNode, idx int) (bool, string, error) {
				n := tl[idx]
				if n.FSTreeHash != "" {
					if err := merkle.Materialize(store, n.FSTreeHash, sandboxDir); err != nil {
						return false, "", err
					}
				}
				passed, out := runShellCommand(sandboxDir, command)
				status := "PASS"
				if !passed {
					status = "FAIL"
				}
				return passed, fmt.Sprintf("Step %d command %s: %s", n.Step, status, compactOneLine(out, 96)), nil
			},
		}
	}

	rep, err := bisect.Run(cap, *branch, opts)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, rep)
	}

	fmt.Fprintf(stdout, "ChronoDAG Causal Bisect | Capsule: %s | Branch: %s\n", rep.CapsuleID, rep.FailedBranch)
	fmt.Fprintln(stdout, strings.Repeat("-", 84))
	fmt.Fprintf(stdout, "Culprit Node    : %s (Step %d) — %s\n", rep.CulpritNodeID, rep.CulpritStep, rep.CulpritLabel)
	fmt.Fprintf(stdout, "Summary         : %s\n", rep.Summary)
	fmt.Fprintln(stdout, "\nTemporal Binary Search Trajectory:")
	for _, s := range rep.SearchSteps {
		verdict := "PASS"
		if !s.Passed {
			verdict = "FAIL"
		}
		fmt.Fprintf(stdout, "  Iter %d: [%02d..%02d] mid=%02d (%s) -> %-4s | %s\n",
			s.Iteration, s.LowStep, s.HighStep, s.MidStep, s.TestedNodeID, verdict, s.Reason)
	}
	fmt.Fprintf(stdout, "\nMinimal Poison Context Blocks (ddmin): %s\n", strings.Join(rep.MinimalPoisonBlocks, ", "))
	fmt.Fprintln(stdout, "Top Causal Responsibility Scores (CRS):")
	for i, c := range rep.CRSScores {
		if i >= 5 {
			break
		}
		fmt.Fprintf(stdout, "  #%d  Step %02d [%-14s]  CRS=%.3f  %s\n", i+1, c.Step, c.NodeID, c.Score, c.Label)
	}
	return nil
}

func cmdDiff(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	fromRef := fs.String("from", "", "source node ID or branch name")
	toRef := fs.String("to", "", "target node ID or branch name")
	asJSON := fs.Bool("json", false, "output structured JSON report")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"json": true})); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("usage: chronodag diff [-from <nodeOrBranch>] [-to <nodeOrBranch>] [-json] <capsule.atrace>")
	}

	cap, err := atrace.LoadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	store, err := cas.NewMemoryStoreFromBlobs(cap.Blobs, false)
	if err != nil {
		return err
	}

	// 1. 节点对节点 Merkle FS Diff（含 -from "" 对比空树到 -to nodeID）
	_, fromIsNode := cap.Nodes[*fromRef]
	_, toIsNode := cap.Nodes[*toRef]
	if toIsNode && (*fromRef == "" || fromIsNode) {
		oldTree := ""
		if fromIsNode {
			oldTree = cap.Nodes[*fromRef].FSTreeHash
		}
		newTree := cap.Nodes[*toRef].FSTreeHash
		diffs, err := merkle.DiffTrees(store, oldTree, newTree)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(stdout, diffs)
		}
		fmt.Fprintf(stdout, "Merkle FS Diff: %s -> %s (%d file(s) changed)\n", *fromRef, *toRef, len(diffs))
		for _, d := range diffs {
			fmt.Fprintf(stdout, "\n[%s] %s (+%d/-%d)\n%s", strings.ToUpper(d.Status), d.Path, d.LinesAdded, d.LinesRemoved, d.UnifiedDiff)
		}
		return nil
	}

	// 2. 分支对分支全量平行宇宙 Diff
	eng, err := dag.NewEngine(cap)
	if err != nil {
		return err
	}
	branchA := *fromRef
	branchB := *toRef
	names := eng.SortedBranchNames()
	if branchA == "" && len(names) > 0 {
		branchA = names[0]
	}
	if branchB == "" && len(names) > 1 {
		branchB = names[1]
	}
	if branchB == "" {
		// 仅有一条分支时自动对比该分支首节点与末节点的工作区 Merkle Diff
		tl, err := eng.Timeline(branchA)
		if err != nil {
			return err
		}
		if len(tl) == 0 {
			if *asJSON {
				return writeJSON(stdout, []schema.FSDiffEntry{})
			}
			fmt.Fprintln(stdout, "No nodes in branch.")
			return nil
		}
		diffs, err := merkle.DiffTrees(store, tl[0].FSTreeHash, tl[len(tl)-1].FSTreeHash)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(stdout, diffs)
		}
		fmt.Fprintf(stdout, "Timeline FS Diff (%s: %s -> %s): %d file(s)\n", branchA, tl[0].ID, tl[len(tl)-1].ID, len(diffs))
		for _, d := range diffs {
			fmt.Fprintf(stdout, "\n[%s] %s (+%d/-%d)\n%s", strings.ToUpper(d.Status), d.Path, d.LinesAdded, d.LinesRemoved, d.UnifiedDiff)
		}
		return nil
	}

	rep, err := eng.ComputeBranchDiff(store, branchA, branchB)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, rep)
	}

	fmt.Fprintf(stdout, "Multiverse Branch Diff: %s (%s) vs %s (%s)\n",
		rep.BranchA, rep.MetricsA.Status, rep.BranchB, rep.MetricsB.Status)
	fmt.Fprintf(stdout, "LCA Anchor      : %s (step %d)\n", rep.LCANodeID, rep.ForkStep)
	fmt.Fprintf(stdout, "Branch A        : %d steps | $%.5f | %d input tok\n", rep.MetricsA.TotalSteps, rep.MetricsA.TotalCostUSD, rep.MetricsA.InputTokens)
	fmt.Fprintf(stdout, "Branch B        : %d steps | $%.5f | %d input tok\n", rep.MetricsB.TotalSteps, rep.MetricsB.TotalCostUSD, rep.MetricsB.InputTokens)
	fmt.Fprintf(stdout, "Workspace Diffs : %d file(s)\n", len(rep.FSDiffs))
	for _, d := range rep.FSDiffs {
		fmt.Fprintf(stdout, "\n[%s] %s (+%d/-%d)\n%s", strings.ToUpper(d.Status), d.Path, d.LinesAdded, d.LinesRemoved, d.UnifiedDiff)
	}
	return nil
}

func cmdFork(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("fork", flag.ContinueOnError)
	fromNode := fs.String("from", "", "historical node ID to fork from")
	newBranch := fs.String("branch", "", "new parallel universe branch name")
	mutJSON := fs.String("mutation", "", "optional JSON-encoded MutationSpec")
	outPath := fs.String("out", "", "output .atrace file path (defaults to updating input file)")
	asJSON := fs.Bool("json", false, "output structured JSON result")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"json": true})); err != nil {
		return err
	}
	if fs.NArg() < 1 || *fromNode == "" || *newBranch == "" {
		return errors.New("usage: chronodag fork -from <nodeID> -branch <newBranch> [-mutation '<json>'] [-out <path>] [-json] <capsule.atrace>")
	}

	inPath := fs.Arg(0)
	cap, err := atrace.LoadFile(inPath)
	if err != nil {
		return err
	}
	var mut *schema.MutationSpec
	if strings.TrimSpace(*mutJSON) != "" {
		var m schema.MutationSpec
		if err := json.Unmarshal([]byte(*mutJSON), &m); err != nil {
			return fmt.Errorf("invalid -mutation json: %w", err)
		}
		mut = &m
	}

	eng, err := dag.NewEngine(cap)
	if err != nil {
		return err
	}
	br, derived, err := eng.ForkWithCounterfactual(*fromNode, *newBranch, mut)
	if err != nil {
		return err
	}

	dest := *outPath
	if dest == "" {
		dest = inPath
	}
	if err := atrace.SaveFile(dest, eng.Capsule()); err != nil {
		return err
	}

	if *asJSON {
		return writeJSON(stdout, map[string]any{
			"branch":       br,
			"derivedNodes": len(derived),
			"outputPath":   dest,
			"totalNodes":   len(eng.Capsule().Nodes),
		})
	}
	fmt.Fprintf(stdout, "Forked branch %q from %s (%d counterfactual node(s) derived, status=%s) -> %s\n",
		br.Name, *fromNode, len(derived), br.Status, dest)
	return nil
}

func runShellCommand(dir, command string) (bool, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "powershell", "-NoProfile", "-Command", command)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", command)
	}
	cmd.Dir = dir
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return err == nil, buf.String()
}

func compactOneLine(s string, limit int) string {
	one := strings.Join(strings.Fields(s), " ")
	if len(one) <= limit {
		return one
	}
	return one[:limit-3] + "..."
}
