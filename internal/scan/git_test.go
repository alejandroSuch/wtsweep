package scan

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// gitT runs a git command in dir and fails the test on error.
func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t.co",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t.co")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestIsMergedSquash(t *testing.T) {
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, repo, "base.txt", "base\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-q", "-m", "init")

	// A squash-merged feature: its diff lands on main as one new commit, so the
	// feature tip is not an ancestor of main.
	gitT(t, repo, "checkout", "-q", "-b", "feature")
	writeFile(t, repo, "feature.txt", "feature\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-q", "-m", "feature work")
	gitT(t, repo, "checkout", "-q", "main")
	gitT(t, repo, "merge", "--squash", "feature")
	gitT(t, repo, "commit", "-q", "-m", "squash feature")

	// An unmerged branch with genuinely new content.
	gitT(t, repo, "checkout", "-q", "-b", "wip")
	writeFile(t, repo, "wip.txt", "wip\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-q", "-m", "wip work")
	gitT(t, repo, "checkout", "-q", "main")

	if !isMerged(repo, "feature", "main") {
		t.Error("squash-merged branch should be detected as merged")
	}
	if isMerged(repo, "wip", "main") {
		t.Error("unmerged branch must not be reported as merged")
	}
}
