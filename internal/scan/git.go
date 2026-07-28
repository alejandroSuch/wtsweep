package scan

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// git runs a git command inside dir and returns trimmed stdout. On failure the
// error carries git's stderr (e.g. "fatal: ...") instead of a bare exit status.
func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
			return "", fmt.Errorf("%s", strings.TrimSpace(string(ee.Stderr)))
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// isGitRepo reports whether dir is a repo root: the top of a working tree, or
// a bare repo whose git dir is dir itself (the canonical `git worktree` layout).
func isGitRepo(dir string) bool {
	abs, _ := filepath.Abs(dir)
	if top, err := git(dir, "rev-parse", "--show-toplevel"); err == nil {
		return sameDir(top, abs)
	}
	// No work tree: accept only a bare repo located at dir, not a subdir of one.
	if bare, err := git(dir, "rev-parse", "--is-bare-repository"); err == nil && bare == "true" {
		if gd, err := git(dir, "rev-parse", "--absolute-git-dir"); err == nil {
			return sameDir(gd, abs)
		}
	}
	return false
}

func sameDir(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	if err1 == nil && err2 == nil {
		return ra == rb
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// worktreeEntry is one record from `git worktree list --porcelain`.
type worktreeEntry struct {
	path       string
	branch     string // short name, empty if detached
	bare       bool
	locked     bool
	lockReason string
}

func listWorktrees(repoDir string) ([]worktreeEntry, error) {
	out, err := git(repoDir, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var entries []worktreeEntry
	var cur worktreeEntry
	flush := func() {
		if cur.path != "" {
			entries = append(entries, cur)
		}
		cur = worktreeEntry{}
	}
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			flush()
			cur.path = strings.TrimPrefix(line, "worktree ")
		case strings.HasPrefix(line, "branch "):
			ref := strings.TrimPrefix(line, "branch ")
			cur.branch = strings.TrimPrefix(ref, "refs/heads/")
		case line == "bare":
			cur.bare = true
		case line == "locked" || strings.HasPrefix(line, "locked "):
			cur.locked = true
			cur.lockReason = strings.TrimPrefix(strings.TrimPrefix(line, "locked"), " ")
		}
	}
	flush()
	return entries, nil
}

// defaultBranch resolves the repo's default branch (origin/HEAD, then main/master).
func defaultBranch(repoDir string) string {
	if ref, err := git(repoDir, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD"); err == nil && ref != "" {
		return strings.TrimPrefix(ref, "refs/remotes/origin/")
	}
	for _, b := range []string{"main", "master"} {
		if _, err := git(repoDir, "rev-parse", "--verify", "--quiet", "refs/heads/"+b); err == nil {
			return b
		}
	}
	return "main"
}

// isDirty reports whether the worktree has uncommitted changes.
func isDirty(wtPath string) bool {
	out, err := git(wtPath, "status", "--porcelain")
	return err == nil && out != ""
}

// unpushedCount counts commits on the current branch not present on its
// upstream. Returns 0 when there is no upstream (nothing to lose remotely
// beyond what merge/PR state already covers).
func unpushedCount(wtPath string) int {
	up, err := git(wtPath, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}")
	if err != nil || up == "" {
		return 0
	}
	out, err := git(wtPath, "rev-list", "--count", up+"..HEAD")
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(out)
	return n
}

// isMerged reports whether branch is fully contained in the default branch,
// checked against both the local and origin ref. It catches ordinary/fast
// forward merges (is-ancestor) and squash merges (patchMerged).
func isMerged(repoDir, branch, base string) bool {
	if branch == "" || branch == base {
		return false
	}
	for _, tip := range []string{base, "origin/" + base} {
		if _, err := git(repoDir, "rev-parse", "--verify", "--quiet", tip); err != nil {
			continue
		}
		if _, err := git(repoDir, "merge-base", "--is-ancestor", branch, tip); err == nil {
			return true
		}
		if patchMerged(repoDir, branch, tip) {
			return true
		}
	}
	return false
}

// patchMerged detects a squash merge: the branch's cumulative diff already
// exists in tip as a single commit, so the branch tip is not an ancestor.
// It builds an ephemeral commit holding the branch's tree with the merge-base
// as parent, then asks `git cherry` (which compares by patch-id) whether tip
// already contains an equivalent patch.
func patchMerged(repoDir, branch, tip string) bool {
	mb, err := git(repoDir, "merge-base", tip, branch)
	if err != nil || mb == "" {
		return false
	}
	tree, err := git(repoDir, "rev-parse", branch+"^{tree}")
	if err != nil {
		return false
	}
	fake, err := git(repoDir, "commit-tree", tree, "-p", mb, "-m", "wtsweep-squash-probe")
	if err != nil || fake == "" {
		return false
	}
	out, err := git(repoDir, "cherry", tip, fake)
	if err != nil {
		return false
	}
	// cherry prefixes "-" when tip already has an equivalent patch, "+" if not.
	return strings.HasPrefix(strings.TrimSpace(out), "-")
}

// fetchPrune refreshes remote-tracking refs and prunes deleted remotes. It is
// best-effort: offline or auth failures are ignored so the scan falls back to
// local refs.
func fetchPrune(repoDir string) {
	_, _ = git(repoDir, "fetch", "--prune", "--quiet")
}

// upstreamGone reports whether the branch's configured upstream no longer
// exists on the remote (e.g. the remote branch was deleted after a merge).
// Requires a recent fetch --prune to be meaningful.
func upstreamGone(repoDir, branch string) bool {
	if branch == "" {
		return false
	}
	out, err := git(repoDir, "for-each-ref", "--format=%(upstream:track,nobracket)", "refs/heads/"+branch)
	if err != nil {
		return false
	}
	return strings.Contains(out, "gone")
}

// DeleteBranch removes a local branch. force uses `git branch -D`, needed for
// squash-merged branches (whose tip is not an ancestor of the base, so the
// safe `-d` refuses them). Callers gate force on wtsweep's own merged
// determination. Returns whether the branch was deleted.
func DeleteBranch(repoDir, branch string, force bool) bool {
	if branch == "" {
		return false
	}
	flag := "-d"
	if force {
		flag = "-D"
	}
	_, err := git(repoDir, "branch", flag, branch)
	return err == nil
}

// lastCommitAgeDays returns the age in days of the worktree's HEAD commit.
func lastCommitAgeDays(wtPath string) int {
	out, err := git(wtPath, "log", "-1", "--format=%ct")
	if err != nil || out == "" {
		return 0
	}
	ts, err := strconv.ParseInt(out, 10, 64)
	if err != nil {
		return 0
	}
	return int(time.Since(time.Unix(ts, 0)).Hours() / 24)
}

// dirSizeMB returns the on-disk size of path in megabytes via `du`, which is
// far faster than walking the tree in Go over large node_modules-style dirs.
func dirSizeMB(path string) int64 {
	out, err := exec.Command("du", "-sk", path).Output()
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return 0
	}
	kb, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return 0
	}
	return kb / 1024
}
