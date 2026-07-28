package main

import (
	"fmt"
	"os"
)

// version is overridden at release time by goreleaser via -ldflags.
var version = "dev"

const usage = `wtsweep - classify and clean up git worktrees

Usage:
  wtsweep scan   [dir] [flags]        classify worktrees under dir
  wtsweep remove [path...] [flags]    remove worktrees (by path or by selector)
  wtsweep tui    [dir] [flags]        interactive cleanup (TTY only)
  wtsweep config path|show|init       inspect or scaffold the config file
  wtsweep version                     print version

dir defaults to the current directory and may be a single repo or a directory
of repos. A worktree's verdict is one of:
  safe    clean, pushed, and merged (or its PR is merged/closed)
  review  clean and pushed but not yet merged
  unsafe  uncommitted or unpushed work - never removed without --force
  locked  the primary worktree - never removable

Common flags:
  --json              emit JSON to stdout (diagnostics go to stderr)
  --quiet, -q         bare worktree paths, one per line (scan only)
  --no-pr             skip gh PR lookups (on by default)
  --no-jira           skip Jira status lookups (on by default when a token is set)
  --fetch             git fetch --prune first: accurate merged/gone checks, slower
  --older-than <age>  only worktrees older than e.g. 30d, 2w
  --verdict <v>       filter/select by verdict (safe|review|unsafe)

remove flags:
  --dir <dir>         selector mode: remove all matching --verdict under dir
  --dry-run           print what would be removed, change nothing
  --force             also remove unsafe worktrees (uses git worktree remove --force)
  --prune-branch      also delete the local branch of each merged worktree
  --yes, -y           skip the interactive confirmation

Exit codes:
  0 success   2 usage error   3 target not found
  4 refused (unsafe without --force / tui without a TTY)   5 partial failure

Config & env (precedence: flag > env > config file > default):
  config file  ~/.config/wtsweep/config.json (XDG_CONFIG_HOME honored; see config init)
  WTSWEEP_TARGET / WTSWEEP_NO_PR / WTSWEEP_NO_JIRA / WTSWEEP_SIZE / WTSWEEP_PROTECT
  WTSWEEP_FETCH / WTSWEEP_PRUNE_BRANCH / WTSWEEP_NO_UPDATE_CHECK
  JIRA_BASE_URL / JIRA_EMAIL (config or env), JIRA_TOKEN (env only, never in config)

Examples:
  wtsweep scan ~/projects --json
  wtsweep scan . --quiet --verdict safe
  wtsweep remove --dir ~/projects --verdict safe --dry-run --json
  wtsweep remove /path/to/wt --yes --json
`

// Exit codes form the documented contract agents branch on.
const (
	exitOK       = 0
	exitUsage    = 2
	exitNotFound = 3
	exitRefused  = 4
	exitPartial  = 5
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(exitUsage)
	}
	switch os.Args[1] {
	case "scan":
		os.Exit(cmdScan(os.Args[2:]))
	case "remove", "rm":
		os.Exit(cmdRemove(os.Args[2:]))
	case "tui":
		os.Exit(cmdTUI(os.Args[2:]))
	case "config":
		os.Exit(cmdConfig(os.Args[2:]))
	case "version", "--version", "-v":
		fmt.Println(version)
		os.Exit(exitOK)
	case "help", "-h", "--help":
		fmt.Print(usage)
		os.Exit(exitOK)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", os.Args[1], usage)
		os.Exit(exitUsage)
	}
}
