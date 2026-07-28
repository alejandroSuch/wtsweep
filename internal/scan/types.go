package scan

// Verdict is the cleanup recommendation for a worktree.
type Verdict string

const (
	// VerdictSafe: clean, pushed, and merged (or its PR is merged/closed).
	VerdictSafe Verdict = "safe"
	// VerdictReview: clean and pushed but not yet merged. User decides.
	VerdictReview Verdict = "review"
	// VerdictUnsafe: uncommitted or unpushed work. Never auto-delete.
	VerdictUnsafe Verdict = "unsafe"
	// VerdictLocked: the primary worktree of a repo. Cannot be removed.
	VerdictLocked Verdict = "locked"
)

// Worktree is a single linked (or primary) worktree with its classification.
type Worktree struct {
	Repo         string   `json:"repo"`
	Path         string   `json:"path"`
	Branch       string   `json:"branch"`
	IsPrimary    bool     `json:"is_primary"`
	Protected    bool     `json:"protected"`
	Dirty        bool     `json:"dirty"`
	Unpushed     int      `json:"unpushed"`
	Merged       bool     `json:"merged"`
	UpstreamGone bool     `json:"upstream_gone"`
	GitLocked    bool     `json:"git_locked,omitempty"`
	PRState      string   `json:"pr_state,omitempty"` // merged | closed | open | none
	PRNumber     int      `json:"pr_number,omitempty"`
	JiraKey      string   `json:"jira_key,omitempty"`
	JiraStatus   string   `json:"jira_status,omitempty"` // Done | In Progress | ... | unknown
	AgeDays      int      `json:"age_days"`
	ReclaimMB    int64    `json:"reclaim_mb"`
	Verdict      Verdict  `json:"verdict"`
	Reasons      []string `json:"reasons"`
}

// Repo groups the worktrees found under a single git repository.
type Repo struct {
	Name      string     `json:"name"`
	Path      string     `json:"path"`
	Worktrees []Worktree `json:"worktrees"`
}

// Options controls how a scan enriches its classification.
type Options struct {
	WithPR   bool     // query gh for PR state
	WithJira bool     // query the Jira REST API for ticket status
	WithSize bool     // compute on-disk size via du (slow on large trees)
	Fetch    bool     // git fetch --prune per repo before classifying
	Protect  []string // branch globs that are never removable (verdict locked)

	// Jira credentials. Token must come from the environment; base/email may
	// come from config. All three required for WithJira to take effect.
	JiraBaseURL string
	JiraEmail   string
	JiraToken   string
}
