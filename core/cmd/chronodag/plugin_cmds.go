package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/chronodag/chronodag/internal/installer"
	"github.com/chronodag/chronodag/internal/mcp"
)

func cmdMCPServe(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("mcp-serve", flag.ContinueOnError)
	// 所有 flag 解析报错强制输出到 stderr，绝不污染 stdout JSON-RPC 通道
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := mcp.NewServer()
	err := srv.ServeStdio(ctx, stdin, stdout, stderr)
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func cmdInstall(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "preview planned changes without writing files")
	printOnly := fs.Bool("print", false, "print host configuration snippet without writing files")
	binaryPath := fs.String("binary", "", "absolute path to chronodag binary (defaults to current executable)")
	configDir := fs.String("config-dir", "", "override target configuration directory")
	lang := fs.String("lang", "en", "plugin bundle language: en | zh")
	asJSON := fs.Bool("json", false, "output structured JSON report")

	bools := map[string]bool{"dry-run": true, "print": true, "json": true}
	if err := fs.Parse(reorderFlags(args, bools)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: chronodag install <host|all> [--lang en|zh] [--dry-run] [--print] [--binary <path>] [--config-dir <dir>] [--json]\nsupported hosts: %s, all",
			strings.Join(installer.AllConcreteHosts, ", "))
	}

	rep, err := installer.Install(installer.Options{
		Host:       fs.Arg(0),
		Lang:       *lang,
		BinaryPath: *binaryPath,
		ConfigDir:  *configDir,
		DryRun:     *dryRun,
		PrintOnly:  *printOnly,
	})
	if err != nil {
		return err
	}

	if *asJSON {
		return writeJSON(stdout, rep)
	}
	if *printOnly {
		for i, r := range rep.Results {
			if len(rep.Results) > 1 {
				if i > 0 {
					fmt.Fprintln(stdout)
				}
				fmt.Fprintf(stdout, "# === ChronoDAG Config Snippet: %s ===\n", r.Host)
			}
			fmt.Fprint(stdout, r.Snippet)
			if !strings.HasSuffix(r.Snippet, "\n") {
				fmt.Fprintln(stdout)
			}
		}
		return nil
	}

	printInstallReport(stdout, rep)
	return nil
}

func cmdUninstall(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "preview planned removals without modifying files")
	configDir := fs.String("config-dir", "", "override target configuration directory")
	asJSON := fs.Bool("json", false, "output structured JSON report")

	bools := map[string]bool{"dry-run": true, "json": true}
	if err := fs.Parse(reorderFlags(args, bools)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: chronodag uninstall <host|all> [--dry-run] [--config-dir <dir>] [--json]\nsupported hosts: %s, all",
			strings.Join(installer.AllConcreteHosts, ", "))
	}

	rep, err := installer.Uninstall(installer.Options{
		Host:      fs.Arg(0),
		ConfigDir: *configDir,
		DryRun:    *dryRun,
	})
	if err != nil {
		return err
	}

	if *asJSON {
		return writeJSON(stdout, rep)
	}
	printInstallReport(stdout, rep)
	return nil
}

func printInstallReport(w io.Writer, rep *installer.Report) {
	mode := rep.Operation
	if rep.DryRun {
		mode += " (dry-run)"
	}
	fmt.Fprintf(w, "ChronoDAG Installer [%s]\n", mode)
	if rep.BinaryPath != "" {
		fmt.Fprintf(w, "Binary: %s\n", rep.BinaryPath)
	}
	fmt.Fprintln(w, strings.Repeat("-", 84))
	for _, r := range rep.Results {
		fmt.Fprintf(w, "[%s] target=%s\n", r.Host, r.TargetDir)
		for _, ch := range r.Changes {
			bak := ""
			if ch.BackupPath != "" {
				bak = fmt.Sprintf(" (backup: %s)", ch.BackupPath)
			}
			fmt.Fprintf(w, "  %-10s %s%s\n", strings.ToUpper(ch.Action), ch.Path, bak)
		}
		for _, note := range r.Notes {
			fmt.Fprintf(w, "  note: %s\n", note)
		}
	}
}
