package scan

import (
	"encoding/json"
	"os/exec"
	"strings"
)

// prInfo mirrors the fields we read from `gh pr view --json`.
type prInfo struct {
	State  string `json:"state"` // OPEN | MERGED | CLOSED
	Number int    `json:"number"`
}

// lookupPR returns the PR state for a branch, or ("none", 0) when there is no
// PR or gh is unavailable/unauthenticated. Never errors: PR data is additive.
func lookupPR(repoDir, branch string) (string, int) {
	if branch == "" {
		return "none", 0
	}
	cmd := exec.Command("gh", "pr", "view", branch, "--json", "state,number")
	cmd.Dir = repoDir
	out, err := cmd.Output()
	if err != nil {
		return "none", 0
	}
	var pr prInfo
	if json.Unmarshal(out, &pr) != nil {
		return "none", 0
	}
	return strings.ToLower(pr.State), pr.Number
}
