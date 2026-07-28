package scan

import "fmt"

// classify assigns a verdict and human-readable reasons to a worktree.
// Order of precedence: primary > unsafe (local work at risk) > safe > review.
func classify(wt *Worktree) {
	switch {
	case wt.IsPrimary:
		wt.Verdict = VerdictLocked
		wt.Reasons = append(wt.Reasons, "primary worktree of the repo")
		return
	case wt.Protected:
		wt.Verdict = VerdictLocked
		wt.Reasons = append(wt.Reasons, fmt.Sprintf("protected branch (%s)", wt.Branch))
		return
	case wt.Dirty && wt.Unpushed > 0:
		wt.Verdict = VerdictUnsafe
		wt.Reasons = append(wt.Reasons, "uncommitted changes", fmt.Sprintf("%d unpushed commit(s)", wt.Unpushed))
		return
	case wt.Dirty:
		wt.Verdict = VerdictUnsafe
		wt.Reasons = append(wt.Reasons, "uncommitted changes")
		return
	case wt.Unpushed > 0:
		wt.Verdict = VerdictUnsafe
		wt.Reasons = append(wt.Reasons, fmt.Sprintf("%d unpushed commit(s)", wt.Unpushed))
		return
	}

	// Clean and pushed from here on. Merge/PR state decides safe vs review.
	switch {
	case wt.PRState == "merged":
		wt.Verdict = VerdictSafe
		wt.Reasons = append(wt.Reasons, fmt.Sprintf("PR #%d merged", wt.PRNumber))
	case wt.Merged:
		wt.Verdict = VerdictSafe
		wt.Reasons = append(wt.Reasons, "branch merged into default branch")
	case wt.PRState == "closed":
		wt.Verdict = VerdictSafe
		wt.Reasons = append(wt.Reasons, fmt.Sprintf("PR #%d closed", wt.PRNumber))
	default:
		wt.Verdict = VerdictReview
		wt.Reasons = append(wt.Reasons, "not merged, no closed PR")
	}

	// Upstream gone is informational: it hints the remote branch was deleted,
	// but on its own it does not prove the work landed, so it never sets safe.
	if wt.UpstreamGone {
		wt.Reasons = append(wt.Reasons, "remote branch gone")
	}
	// A git-locked worktree classifies normally, but removal needs --force.
	if wt.GitLocked {
		wt.Reasons = append(wt.Reasons, "git-locked (needs --force to remove)")
	}

	// Jira status is additive context, never the sole basis for deletion.
	if wt.JiraStatus != "" && wt.JiraStatus != "unknown" {
		wt.Reasons = append(wt.Reasons, fmt.Sprintf("%s: %s", wt.JiraKey, wt.JiraStatus))
	}
}
