package scan

import "testing"

func TestClassify(t *testing.T) {
	cases := []struct {
		name string
		wt   Worktree
		want Verdict
	}{
		{"primary", Worktree{IsPrimary: true}, VerdictLocked},
		{"protected", Worktree{Protected: true, Branch: "main"}, VerdictLocked},
		{"dirty", Worktree{Dirty: true}, VerdictUnsafe},
		{"unpushed", Worktree{Unpushed: 2}, VerdictUnsafe},
		{"dirty beats merged", Worktree{Dirty: true, Merged: true}, VerdictUnsafe},
		{"pr merged", Worktree{PRState: "merged", PRNumber: 7}, VerdictSafe},
		{"branch merged", Worktree{Merged: true}, VerdictSafe},
		{"pr closed", Worktree{PRState: "closed"}, VerdictSafe},
		{"clean unmerged", Worktree{PRState: "open"}, VerdictReview},
		{"clean no pr", Worktree{PRState: "none"}, VerdictReview},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wt := c.wt
			classify(&wt)
			if wt.Verdict != c.want {
				t.Errorf("got %q, want %q (reasons: %v)", wt.Verdict, c.want, wt.Reasons)
			}
		})
	}
}

func TestClassifyUnsafePrecedence(t *testing.T) {
	// Local work at risk must win over a merged PR: never lose commits.
	wt := Worktree{Unpushed: 1, PRState: "merged", Merged: true}
	classify(&wt)
	if wt.Verdict != VerdictUnsafe {
		t.Fatalf("unpushed work with merged PR must be unsafe, got %q", wt.Verdict)
	}
}

func TestIsProtected(t *testing.T) {
	globs := []string{"main", "release/*"}
	cases := map[string]bool{
		"main":            true,
		"release/1.2":     true,
		"feature/x":       false,
		"":                false,
		"mainish":         false,
		"release/1.2/foo": false, // filepath.Match: * does not cross '/'
	}
	for branch, want := range cases {
		if got := isProtected(branch, globs); got != want {
			t.Errorf("isProtected(%q) = %v, want %v", branch, got, want)
		}
	}
}

func TestJiraKeyFromBranch(t *testing.T) {
	cases := map[string]string{
		"feat/AGP-403-deterministic": "AGP-403",
		"GKCS-9176-release-fixup":    "GKCS-9176",
		"no-key-here":                "",
		"lowercase-agp-1":            "",
	}
	for branch, want := range cases {
		if got := jiraKeyFromBranch(branch); got != want {
			t.Errorf("jiraKeyFromBranch(%q) = %q, want %q", branch, got, want)
		}
	}
}
