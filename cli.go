package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/asuch/wtsweep/internal/config"
	"github.com/asuch/wtsweep/internal/scan"
	"github.com/asuch/wtsweep/internal/tui"
)

// parseFlags parses argv allowing flags and positional args to be interspersed
// (Go's flag package stops at the first positional). Returns the collected
// positional args, or ok=false on a parse error.
func parseFlags(fs *flag.FlagSet, argv []string) (positional []string, ok bool) {
	rest := argv
	for len(rest) > 0 {
		if err := fs.Parse(rest); err != nil {
			return nil, false
		}
		rest = fs.Args()
		if len(rest) > 0 {
			positional = append(positional, rest[0])
			rest = rest[1:]
		}
	}
	return positional, true
}

// resolveTarget picks the scan target: an explicit path arg wins, else the
// configured default.
func resolveTarget(args []string, cfg config.Config) string {
	if len(args) > 0 {
		return args[0]
	}
	return cfg.Target
}

// buildOptions assembles scan.Options from config plus per-invocation flags.
func buildOptions(cfg config.Config, noPR, noJira, withSize bool) scan.Options {
	base, email, token := config.ResolveJira(cfg)
	return scan.Options{
		WithPR:      !noPR,
		WithJira:    !noJira,
		WithSize:    withSize,
		Protect:     cfg.ProtectBranches,
		JiraBaseURL: base,
		JiraEmail:   email,
		JiraToken:   token,
	}
}

// cliError is the structured error emitted to stderr under --json. The `code`
// is a stable string agents can match on; `hint` suggests a recovery step.
type cliError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
	Input   string `json:"input,omitempty"`
}

// fail reports err (JSON when asJSON) and returns the exit code to propagate.
func fail(asJSON bool, code int, e cliError) int {
	if asJSON {
		json.NewEncoder(os.Stderr).Encode(map[string]cliError{"error": e})
	} else {
		msg := "error: " + e.Message
		if e.Input != "" {
			msg += " (" + e.Input + ")"
		}
		if e.Hint != "" {
			msg += "\nhint: " + e.Hint
		}
		fmt.Fprintln(os.Stderr, msg)
	}
	return code
}

func parseVerdict(s string) (scan.Verdict, bool) {
	switch scan.Verdict(s) {
	case scan.VerdictSafe, scan.VerdictReview, scan.VerdictUnsafe:
		return scan.Verdict(s), true
	case "":
		return "", true // no filter
	default:
		return "", false
	}
}

func cmdScan(argv []string) int {
	cfg := config.Load()
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "emit JSON")
	quiet := fs.Bool("quiet", false, "bare paths, one per line")
	fs.BoolVar(quiet, "q", false, "bare paths, one per line")
	noPR := fs.Bool("no-pr", cfg.NoPR, "skip gh PR lookups")
	noJira := fs.Bool("no-jira", cfg.NoJira, "skip Jira status lookups")
	withSize := fs.Bool("size", cfg.Size, "compute on-disk size (slow)")
	verdictFlag := fs.String("verdict", "", "filter by verdict")
	args, ok := parseFlags(fs, argv)
	if !ok {
		return exitUsage
	}
	verdict, ok := parseVerdict(*verdictFlag)
	if !ok {
		return fail(*asJSON, exitUsage, cliError{Code: "bad_verdict",
			Message: "invalid --verdict", Input: *verdictFlag, Hint: "use safe|review|unsafe"})
	}
	dir := resolveTarget(args, cfg)
	repos, err := scan.Scan(dir, buildOptions(cfg, *noPR, *noJira, *withSize))
	if err != nil {
		return fail(*asJSON, exitNotFound, cliError{Code: "not_found",
			Message: err.Error(), Input: dir, Hint: "pass a git repo or a directory of repos"})
	}
	repos = filterRepos(repos, verdict)

	switch {
	case *quiet:
		for _, r := range repos {
			for _, wt := range r.Worktrees {
				if wt.Verdict != scan.VerdictLocked {
					fmt.Println(wt.Path)
				}
			}
		}
	case *asJSON:
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(repos)
	default:
		printText(repos)
	}
	return exitOK
}

func cmdRemove(argv []string) int {
	cfg := config.Load()
	fs := flag.NewFlagSet("remove", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "emit JSON")
	dryRun := fs.Bool("dry-run", false, "change nothing")
	force := fs.Bool("force", false, "also remove unsafe worktrees")
	trash := fs.Bool("trash", false, "move to OS trash instead of deleting")
	yes := fs.Bool("yes", false, "skip confirmation")
	fs.BoolVar(yes, "y", false, "skip confirmation")
	dirSel := fs.String("dir", "", "selector mode: scan this dir")
	noPR := fs.Bool("no-pr", cfg.NoPR, "skip gh PR lookups")
	noJira := fs.Bool("no-jira", cfg.NoJira, "skip Jira status lookups")
	verdictFlag := fs.String("verdict", "", "selector: verdict to remove")
	args, ok := parseFlags(fs, argv)
	if !ok {
		return exitUsage
	}
	verdict, ok := parseVerdict(*verdictFlag)
	if !ok {
		return fail(*asJSON, exitUsage, cliError{Code: "bad_verdict",
			Message: "invalid --verdict", Input: *verdictFlag, Hint: "use safe|review|unsafe"})
	}

	targets, ec := resolveTargets(args, *dirSel, verdict, buildOptions(cfg, *noPR, *noJira, false), *asJSON)
	if ec != exitOK {
		return ec
	}
	if len(targets) == 0 {
		return emitRemoval(*asJSON, nil, exitOK, "no matching worktrees")
	}

	if *trash && !scan.TrashAvailable() {
		return fail(*asJSON, exitUsage, cliError{Code: "no_trash",
			Message: "no OS trash mechanism available here",
			Hint:    "on Linux install glib (gio) or trash-cli; or drop --trash to delete"})
	}

	// Refuse unsafe removals unless forced. Trashing is recoverable, so it is
	// exempt: local work goes to the trash, not oblivion.
	if !*trash {
		var blocked []target
		for _, t := range targets {
			if t.verdict == scan.VerdictUnsafe && !*force {
				blocked = append(blocked, t)
			}
		}
		if len(blocked) > 0 {
			return fail(*asJSON, exitRefused, cliError{Code: "unsafe_refused",
				Message: fmt.Sprintf("%d worktree(s) have uncommitted or unpushed work", len(blocked)),
				Hint:    "pass --force to delete anyway, --trash to move them to the trash, or commit/push first"})
		}
	}

	if *dryRun {
		note := "dry-run"
		if *trash {
			note = "dry-run (would move to trash)"
		}
		return emitRemoval(*asJSON, planResults(targets), exitOK, note)
	}
	if !*yes && !*asJSON {
		if !confirm(targets) {
			return fail(false, exitOK, cliError{Code: "cancelled", Message: "cancelled"})
		}
	}
	results, failed := doRemove(targets, *force, *trash)
	code := exitOK
	if failed > 0 {
		code = exitPartial
	}
	return emitRemoval(*asJSON, results, code, "")
}

func cmdTUI(argv []string) int {
	cfg := config.Load()
	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	noPR := fs.Bool("no-pr", cfg.NoPR, "skip gh PR lookups")
	noJira := fs.Bool("no-jira", cfg.NoJira, "skip Jira status lookups")
	withSize := fs.Bool("size", cfg.Size, "compute on-disk size (slow)")
	args, ok := parseFlags(fs, argv)
	if !ok {
		return exitUsage
	}
	if !isatty(os.Stdout) {
		return fail(false, exitRefused, cliError{Code: "no_tty",
			Message: "tui requires an interactive terminal", Hint: "use `wtsweep scan --json` or `wtsweep remove` for agents"})
	}
	dir := resolveTarget(args, cfg)
	if err := tui.Run(dir, buildOptions(cfg, *noPR, *noJira, *withSize)); err != nil {
		return fail(false, exitNotFound, cliError{Code: "tui_error", Message: err.Error()})
	}
	return exitOK
}

func cmdConfig(argv []string) int {
	sub := ""
	if len(argv) > 0 {
		sub = argv[0]
	}
	switch sub {
	case "path":
		fmt.Println(config.Path())
		return exitOK
	case "show", "":
		// Effective config (file + env). The token is shown as a presence
		// boolean, never its value.
		cfg := config.Load()
		base, email, token := config.ResolveJira(cfg)
		out := map[string]any{
			"path":             config.Path(),
			"target":           cfg.Target,
			"no_pr":            cfg.NoPR,
			"no_jira":          cfg.NoJira,
			"size":             cfg.Size,
			"protect_branches": cfg.ProtectBranches,
			"jira_base_url":    base,
			"jira_email":       email,
			"jira_token_set":   token != "",
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(out)
		return exitOK
	case "init":
		force := len(argv) > 1 && (argv[1] == "--force" || argv[1] == "-f")
		p, err := config.Init(force)
		if err == os.ErrExist {
			return fail(false, exitUsage, cliError{Code: "exists",
				Message: "config already exists", Input: p, Hint: "pass --force to overwrite"})
		}
		if err != nil {
			return fail(false, exitNotFound, cliError{Code: "write_failed", Message: err.Error(), Input: p})
		}
		fmt.Println("wrote", p)
		return exitOK
	default:
		return fail(false, exitUsage, cliError{Code: "bad_subcommand",
			Message: "unknown config subcommand", Input: sub, Hint: "use path|show|init"})
	}
}

func filterRepos(repos []scan.Repo, v scan.Verdict) []scan.Repo {
	if v == "" {
		return repos
	}
	var out []scan.Repo
	for _, r := range repos {
		var kept []scan.Worktree
		for _, wt := range r.Worktrees {
			if wt.Verdict == v {
				kept = append(kept, wt)
			}
		}
		if len(kept) > 0 {
			r.Worktrees = kept
			out = append(out, r)
		}
	}
	return out
}

func printText(repos []scan.Repo) {
	var total int64
	for _, r := range repos {
		fmt.Printf("\n%s\n", r.Name)
		for _, wt := range r.Worktrees {
			if wt.Verdict == scan.VerdictLocked {
				continue
			}
			total += wt.ReclaimMB
			fmt.Printf("  [%-6s] %-30s %5dMB  %dd  %s\n",
				wt.Verdict, trunc(wt.Branch, 30), wt.ReclaimMB, wt.AgeDays, strings.Join(wt.Reasons, ", "))
		}
	}
	fmt.Printf("\nreclaimable across non-locked worktrees: %dMB\n", total)
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}
