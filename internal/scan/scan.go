package scan

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
)

// Scan inspects target and returns the repos and their worktrees. target may be
// a single git repo or a directory containing repos (one level deep).
func Scan(target string, opts Options) ([]Repo, error) {
	return ScanWithProgress(target, opts, nil)
}

// ScanWithProgress is Scan with an optional callback invoked as each repo
// finishes, reporting how many are done out of the total and the repo's name.
// The callback runs on worker goroutines, so it must be safe for concurrent
// use and must not block.
func ScanWithProgress(target string, opts Options, progress func(done, total int, name string)) ([]Repo, error) {
	abs, err := filepath.Abs(target)
	if err != nil {
		return nil, err
	}
	repoDirs, err := discoverRepos(abs)
	if err != nil {
		return nil, err
	}
	var jira *jiraClient
	if opts.WithJira {
		jira = newJiraClient(opts.JiraBaseURL, opts.JiraEmail, opts.JiraToken)
	}

	// Scan repos concurrently: each does git + du + optional gh/Jira I/O, so a
	// directory of many repos is I/O-bound and parallelizes well. The repo
	// semaphore bounds how many repos are in flight (fetch/list); the shared
	// worktree semaphore bounds the total enrich fan-out (git status + gh + du)
	// across all repos, so a directory of repos each with many worktrees cannot
	// spawn hundreds of concurrent gh calls and hit rate limits.
	total := len(repoDirs)
	results := make([]*Repo, len(repoDirs))
	sem := make(chan struct{}, runtime.NumCPU())
	wtSem := make(chan struct{}, max(4, runtime.NumCPU()*2))
	var wg sync.WaitGroup
	var pmu sync.Mutex
	done := 0
	for i, rd := range repoDirs {
		wg.Add(1)
		go func(i int, rd string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if r, err := scanRepo(rd, opts, jira, wtSem); err == nil {
				results[i] = &r
			}
			if progress != nil {
				pmu.Lock()
				done++
				d := done
				pmu.Unlock()
				progress(d, total, filepath.Base(rd))
			}
		}(i, rd)
	}
	wg.Wait()

	var repos []Repo
	for _, r := range results {
		if r != nil {
			repos = append(repos, *r)
		}
	}
	sort.Slice(repos, func(i, j int) bool { return repos[i].Name < repos[j].Name })
	return repos, nil
}

// discoverRepos returns [target] if it is a repo, else its immediate git
// subdirectories.
func discoverRepos(abs string) ([]string, error) {
	if isGitRepo(abs) {
		return []string{abs}, nil
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}
	// isGitRepo spawns `git rev-parse` per candidate; a projects dir can hold
	// dozens, so probe them concurrently.
	hits := make([]string, len(entries))
	sem := make(chan struct{}, runtime.NumCPU())
	var wg sync.WaitGroup
	for i, e := range entries {
		if !e.IsDir() {
			continue
		}
		wg.Add(1)
		go func(i int, name string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			p := filepath.Join(abs, name)
			if isGitRepo(p) {
				hits[i] = p
			}
		}(i, e.Name())
	}
	wg.Wait()

	var repos []string
	for _, p := range hits {
		if p != "" {
			repos = append(repos, p)
		}
	}
	if len(repos) == 0 {
		return nil, fmt.Errorf("%s is neither a git repo nor a directory of repos", abs)
	}
	return repos, nil
}

func scanRepo(repoDir string, opts Options, jira *jiraClient, wtSem chan struct{}) (Repo, error) {
	if opts.Fetch {
		fetchPrune(repoDir) // freshen origin refs so merged/gone checks are accurate
	}
	entries, err := listWorktrees(repoDir)
	if err != nil {
		return Repo{}, err
	}
	base := defaultBranch(repoDir)
	r := Repo{Name: filepath.Base(repoDir), Path: repoDir}

	// Build the worktree list first, flagging the primary (first non-bare). A
	// bare repo has no primary working tree, so nothing is flagged there.
	primaryTaken := len(entries) > 0 && entries[0].bare
	for _, e := range entries {
		if e.bare {
			continue
		}
		isPrimary := !primaryTaken
		primaryTaken = true
		r.Worktrees = append(r.Worktrees, Worktree{
			Repo: r.Name, Path: e.path, Branch: e.branch, IsPrimary: isPrimary, GitLocked: e.locked,
		})
	}

	// Enrich non-primary worktrees concurrently: `git status` on large trees
	// (node_modules) dominates, so a repo with several worktrees parallelizes.
	var wg sync.WaitGroup
	for i := range r.Worktrees {
		wt := &r.Worktrees[i]
		if wt.IsPrimary {
			classify(wt)
			continue
		}
		if isProtected(wt.Branch, opts.Protect) {
			wt.Protected = true
			classify(wt)
			continue
		}
		wg.Add(1)
		go func(wt *Worktree) {
			defer wg.Done()
			wtSem <- struct{}{} // bound total enrich fan-out across all repos
			defer func() { <-wtSem }()
			wt.Dirty = isDirty(wt.Path)
			wt.Unpushed = unpushedCount(wt.Path)
			wt.Merged = isMerged(repoDir, wt.Branch, base)
			wt.UpstreamGone = upstreamGone(repoDir, wt.Branch)
			wt.AgeDays = lastCommitAgeDays(wt.Path)
			if opts.WithSize {
				wt.ReclaimMB = dirSizeMB(wt.Path)
			}
			// Query the PR only when git could not already prove the branch is
			// merged: a network round-trip per worktree is the scan bottleneck.
			if opts.WithPR && !wt.Merged {
				wt.PRState, wt.PRNumber = lookupPR(repoDir, wt.Branch)
			}
			if wt.JiraKey = jiraKeyFromBranch(wt.Branch); wt.JiraKey != "" && jira != nil {
				wt.JiraStatus = jira.status(wt.JiraKey)
			}
			classify(wt)
		}(wt)
	}
	wg.Wait()
	return r, nil
}

// isProtected reports whether branch matches any of the given globs.
func isProtected(branch string, globs []string) bool {
	if branch == "" {
		return false
	}
	for _, g := range globs {
		if ok, _ := filepath.Match(g, branch); ok {
			return true
		}
	}
	return false
}

// RepoRoot returns the primary worktree path for the repo that wtPath belongs
// to. `git worktree remove` must be driven from the repo, not from inside the
// worktree being removed.
func RepoRoot(wtPath string) (string, error) {
	entries, err := listWorktrees(wtPath)
	if err != nil {
		return "", err
	}
	if len(entries) == 0 {
		return "", fmt.Errorf("%s is not inside a git worktree", wtPath)
	}
	return entries[0].path, nil
}

// Remove deletes a worktree via `git worktree remove`. force allows removal of
// a worktree with local modifications; callers must gate that behind explicit
// user intent.
func Remove(repoPath, wtPath string, force bool) error {
	args := []string{"worktree", "remove", wtPath}
	if force {
		args = append(args, "--force")
	}
	_, err := git(repoPath, args...)
	if err != nil && force {
		// A `git worktree lock` refuses removal. Only clear it under force
		// (the lock is an explicit claim), then retry.
		if _, e := git(repoPath, "worktree", "unlock", wtPath); e == nil {
			_, err = git(repoPath, args...)
		}
	}
	return err
}
