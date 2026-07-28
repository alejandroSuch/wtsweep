package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/alejandroSuch/wtsweep/internal/config"
	"github.com/alejandroSuch/wtsweep/internal/scan"
	"github.com/alejandroSuch/wtsweep/internal/tui"
	"github.com/alejandroSuch/wtsweep/internal/update"
)

// updateEnabled reports whether the once-a-day new-release check should run:
// only for interactive stderr and when not disabled in config/env.
func updateEnabled(cfg config.Config) bool {
	return !cfg.NoUpdateCheck && isatty(os.Stderr)
}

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
func buildOptions(cfg config.Config, noPR, noJira, withSize, fetch bool) scan.Options {
	base, email, token := config.ResolveJira(cfg)
	return scan.Options{
		WithPR:      !noPR,
		WithJira:    !noJira,
		WithSize:    withSize,
		Fetch:       fetch,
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
	fetch := fs.Bool("fetch", cfg.Fetch, "git fetch --prune first (accurate but slower)")
	olderThan := fs.String("older-than", "", "only worktrees older than e.g. 30d, 2w")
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
	minAge, ok := parseAgeDays(*olderThan)
	if !ok {
		return fail(*asJSON, exitUsage, cliError{Code: "bad_age",
			Message: "invalid --older-than", Input: *olderThan, Hint: "use e.g. 30d, 2w"})
	}
	dir := resolveTarget(args, cfg)
	repos, err := scan.Scan(dir, buildOptions(cfg, *noPR, *noJira, *withSize, *fetch))
	if err != nil {
		return fail(*asJSON, exitNotFound, cliError{Code: "not_found",
			Message: err.Error(), Input: dir, Hint: "pass a git repo or a directory of repos"})
	}
	repos = filterRepos(repos, verdict, minAge)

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
		if updateEnabled(cfg) {
			if n := update.Notice(version); n != "" {
				fmt.Fprintln(os.Stderr, n)
			}
		}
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
	yes := fs.Bool("yes", false, "skip confirmation")
	fs.BoolVar(yes, "y", false, "skip confirmation")
	dirSel := fs.String("dir", "", "selector mode: scan this dir")
	noPR := fs.Bool("no-pr", cfg.NoPR, "skip gh PR lookups")
	noJira := fs.Bool("no-jira", cfg.NoJira, "skip Jira status lookups")
	fetch := fs.Bool("fetch", cfg.Fetch, "git fetch --prune first (accurate but slower)")
	pruneBranch := fs.Bool("prune-branch", cfg.PruneBranch, "also delete the local branch if merged")
	olderThan := fs.String("older-than", "", "selector: only worktrees older than e.g. 30d, 2w")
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
	minAge, ok := parseAgeDays(*olderThan)
	if !ok {
		return fail(*asJSON, exitUsage, cliError{Code: "bad_age",
			Message: "invalid --older-than", Input: *olderThan, Hint: "use e.g. 30d, 2w"})
	}

	targets, ec := resolveTargets(args, *dirSel, verdict, minAge, buildOptions(cfg, *noPR, *noJira, false, *fetch), *asJSON)
	if ec != exitOK {
		return ec
	}
	if len(targets) == 0 {
		return emitRemoval(*asJSON, nil, exitOK, "no matching worktrees")
	}

	// Refuse without --force when a target either has local work at risk
	// (unsafe) or carries a git lock (an explicit claim we won't clear silently).
	if !*force {
		var unsafe, locked int
		for _, t := range targets {
			if t.verdict == scan.VerdictUnsafe {
				unsafe++
			} else if t.locked {
				locked++
			}
		}
		if unsafe+locked > 0 {
			return fail(*asJSON, exitRefused, cliError{Code: "force_required",
				Message: fmt.Sprintf("%d worktree(s) need --force: %d unsafe, %d git-locked", unsafe+locked, unsafe, locked),
				Hint:    "pass --force to unlock/remove them, or commit/push/unlock first"})
		}
	}

	if *dryRun {
		return emitRemoval(*asJSON, planResults(targets), exitOK, "dry-run")
	}
	if !*yes && !*asJSON {
		if !confirm(targets) {
			return fail(false, exitOK, cliError{Code: "cancelled", Message: "cancelled"})
		}
	}
	results, failed := doRemove(targets, *force, *pruneBranch)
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
	fetch := fs.Bool("fetch", cfg.Fetch, "git fetch --prune first (accurate but slower)")
	pruneBranch := fs.Bool("prune-branch", cfg.PruneBranch, "also delete the local branch if merged")
	args, ok := parseFlags(fs, argv)
	if !ok {
		return exitUsage
	}
	if !isatty(os.Stdout) {
		return fail(false, exitRefused, cliError{Code: "no_tty",
			Message: "tui requires an interactive terminal", Hint: "use `wtsweep scan --json` or `wtsweep remove` for agents"})
	}
	dir := resolveTarget(args, cfg)
	upd := ""
	if updateEnabled(cfg) {
		upd = version
	}
	if err := tui.Run(dir, buildOptions(cfg, *noPR, *noJira, *withSize, *fetch), *pruneBranch, upd); err != nil {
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

func filterRepos(repos []scan.Repo, v scan.Verdict, minAge int) []scan.Repo {
	if v == "" && minAge <= 0 {
		return repos
	}
	var out []scan.Repo
	for _, r := range repos {
		var kept []scan.Worktree
		for _, wt := range r.Worktrees {
			if v != "" && wt.Verdict != v {
				continue
			}
			if minAge > 0 && wt.AgeDays < minAge {
				continue
			}
			kept = append(kept, wt)
		}
		if len(kept) > 0 {
			r.Worktrees = kept
			out = append(out, r)
		}
	}
	return out
}

// parseAgeDays parses an age like "30d" or "2w" into whole days. Sub-day units
// are rejected rather than silently rounding to 0 (which would disable the
// filter and, for remove, delete everything). Empty string means "no filter".
func parseAgeDays(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, true
	}
	unit := s[len(s)-1]
	n, err := strconv.Atoi(s[:len(s)-1])
	if err != nil || n <= 0 {
		return 0, false
	}
	switch unit {
	case 'd':
		return n, true
	case 'w':
		return n * 7, true
	default:
		return 0, false
	}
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
