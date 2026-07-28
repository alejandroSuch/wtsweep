package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	isattypkg "github.com/mattn/go-isatty"

	"github.com/alejandroSuch/wtsweep/internal/scan"
)

type target struct {
	repoPath string
	wtPath   string
	branch   string
	verdict  scan.Verdict
	merged   bool
	locked   bool // git-locked worktree; removal needs --force
}

type removeResult struct {
	Path          string       `json:"path"`
	Branch        string       `json:"branch"`
	Verdict       scan.Verdict `json:"verdict"`
	Status        string       `json:"status"` // removed | would-remove | failed
	BranchDeleted bool         `json:"branch_deleted,omitempty"`
	Error         string       `json:"error,omitempty"`
}

// resolveTargets builds the removal set from either explicit paths or a
// selector (--dir + --verdict). It returns an exit code != exitOK on failure.
func resolveTargets(paths []string, dirSel string, verdict scan.Verdict, minAge int, opts scan.Options, asJSON bool) ([]target, int) {
	if dirSel != "" && len(paths) > 0 {
		return nil, fail(asJSON, exitUsage, cliError{Code: "conflicting_input",
			Message: "pass either paths or --dir, not both"})
	}

	if dirSel != "" {
		if verdict == "" {
			return nil, fail(asJSON, exitUsage, cliError{Code: "verdict_required",
				Message: "selector mode requires --verdict", Hint: "e.g. --verdict safe"})
		}
		repos, err := scan.Scan(dirSel, opts)
		if err != nil {
			return nil, fail(asJSON, exitNotFound, cliError{Code: "not_found", Message: err.Error(), Input: dirSel})
		}
		var ts []target
		for _, r := range repos {
			for _, wt := range r.Worktrees {
				if wt.Verdict != verdict {
					continue
				}
				if minAge > 0 && wt.AgeDays < minAge {
					continue
				}
				ts = append(ts, target{r.Path, wt.Path, wt.Branch, wt.Verdict, wt.Merged, wt.GitLocked})
			}
		}
		return ts, exitOK
	}

	if len(paths) == 0 {
		return nil, fail(asJSON, exitUsage, cliError{Code: "no_target",
			Message: "no paths and no --dir selector given", Hint: "wtsweep remove <path> | --dir <dir> --verdict <v>"})
	}

	// Path mode: classify each path via a scan of its owning repo (cached).
	cache := map[string]*scan.Repo{}
	var ts []target
	for _, p := range paths {
		abs, _ := filepath.Abs(p)
		root, err := scan.RepoRoot(abs)
		if err != nil {
			return nil, fail(asJSON, exitNotFound, cliError{Code: "not_a_worktree",
				Message: err.Error(), Input: p})
		}
		r, ok := cache[root]
		if !ok {
			repos, err := scan.Scan(root, opts)
			if err != nil || len(repos) == 0 {
				return nil, fail(asJSON, exitNotFound, cliError{Code: "scan_failed", Message: "cannot classify " + root, Input: p})
			}
			r = &repos[0]
			cache[root] = r
		}
		wt := findWorktree(r, abs)
		if wt == nil {
			return nil, fail(asJSON, exitNotFound, cliError{Code: "not_found",
				Message: "path is not a worktree of its repo", Input: p})
		}
		if wt.Verdict == scan.VerdictLocked {
			return nil, fail(asJSON, exitRefused, cliError{Code: "locked",
				Message: "refusing to remove the primary worktree", Input: p})
		}
		ts = append(ts, target{root, wt.Path, wt.Branch, wt.Verdict, wt.Merged, wt.GitLocked})
	}
	return ts, exitOK
}

func findWorktree(r *scan.Repo, absPath string) *scan.Worktree {
	for i := range r.Worktrees {
		wtAbs, _ := filepath.Abs(r.Worktrees[i].Path)
		if wtAbs == absPath {
			return &r.Worktrees[i]
		}
	}
	return nil
}

func planResults(ts []target) []removeResult {
	out := make([]removeResult, 0, len(ts))
	for _, t := range ts {
		out = append(out, removeResult{Path: t.wtPath, Branch: t.branch, Verdict: t.verdict, Status: "would-remove"})
	}
	return out
}

func doRemove(ts []target, force, pruneBranch bool) ([]removeResult, int) {
	out := make([]removeResult, 0, len(ts))
	failed := 0
	for _, t := range ts {
		res := removeResult{Path: t.wtPath, Branch: t.branch, Verdict: t.verdict, Status: "removed"}
		if err := scan.Remove(t.repoPath, t.wtPath, force || t.verdict == scan.VerdictUnsafe); err != nil {
			res.Status = "failed"
			res.Error = err.Error()
			failed++
		} else if pruneBranch && t.merged {
			// Only prune branches wtsweep confirmed merged (incl. squash). Force
			// (-D) is required because a squash-merged tip is not an ancestor of
			// the base, so the safe -d would refuse it.
			res.BranchDeleted = scan.DeleteBranch(t.repoPath, t.branch, true)
		}
		out = append(out, res)
	}
	return out, failed
}

func emitRemoval(asJSON bool, results []removeResult, code int, note string) int {
	if asJSON {
		payload := map[string]any{"results": results}
		if note != "" {
			payload["note"] = note
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(payload)
		return code
	}
	if note != "" && len(results) == 0 {
		fmt.Println(note)
		return code
	}
	for _, r := range results {
		line := fmt.Sprintf("%-11s %s", r.Status, r.Path)
		if r.Error != "" {
			line += "  (" + r.Error + ")"
		}
		fmt.Println(line)
	}
	return code
}

func confirm(ts []target) bool {
	fmt.Fprintf(os.Stderr, "About to remove %d worktree(s):\n", len(ts))
	for _, t := range ts {
		fmt.Fprintf(os.Stderr, "  [%s] %s\n", t.verdict, t.wtPath)
	}
	fmt.Fprint(os.Stderr, "Proceed? [y/N] ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	line = strings.ToLower(strings.TrimSpace(line))
	return line == "y" || line == "yes"
}

// isatty reports whether f is an interactive terminal. A plain char-device
// check is not enough: /dev/null is a char device but not a TTY.
func isatty(f *os.File) bool {
	return isattypkg.IsTerminal(f.Fd())
}
