// Package config resolves wtsweep settings from defaults, a JSON config file,
// and environment variables. Precedence (low to high): defaults < file < env.
// Command-line flags override all of these and are applied by the caller.
package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// Config holds the resolved, flag-overridable defaults.
//
// Secrets are deliberately absent: the Jira API token is read only from the
// JIRA_TOKEN env var, never persisted here. base URL and email are not secret
// and may live in the file for convenience.
type Config struct {
	Target          string   `json:"target"`
	NoPR            bool     `json:"no_pr"`
	NoJira          bool     `json:"no_jira"`
	Size            bool     `json:"size"`
	Fetch           bool     `json:"fetch"`           // git fetch --prune before scanning
	PruneBranch     bool     `json:"prune_branch"`    // delete the local branch when removing a merged worktree
	NoUpdateCheck   bool     `json:"no_update_check"` // disable the once-a-day new-release check
	ProtectBranches []string `json:"protect_branches"`
	JiraBaseURL     string   `json:"jira_base_url"`
	JiraEmail       string   `json:"jira_email"`
	// JiraToken is stored 0600, env-overridable (gh/aws-style).
	JiraToken string `json:"jira_token,omitempty"`
}

// Defaults returns the built-in configuration.
func Defaults() Config {
	return Config{
		Target:          ".",
		ProtectBranches: []string{"main", "master", "develop"},
	}
}

// Path returns the config file location, honoring XDG_CONFIG_HOME.
func Path() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "wtsweep", "config.json")
}

// Load merges defaults, the config file (if present), then environment
// variables. It never errors on a missing file: absence means "use defaults".
func Load() Config {
	cfg := Defaults()
	if data, err := os.ReadFile(Path()); err == nil {
		var fromFile Config
		if json.Unmarshal(data, &fromFile) == nil {
			cfg.merge(fromFile)
		}
	}
	cfg.applyEnv()
	return cfg
}

// merge overlays non-zero fields of o onto c.
func (c *Config) merge(o Config) {
	if o.Target != "" {
		c.Target = o.Target
	}
	c.NoPR = c.NoPR || o.NoPR
	c.NoJira = c.NoJira || o.NoJira
	c.Size = c.Size || o.Size
	c.Fetch = c.Fetch || o.Fetch
	c.PruneBranch = c.PruneBranch || o.PruneBranch
	c.NoUpdateCheck = c.NoUpdateCheck || o.NoUpdateCheck
	if len(o.ProtectBranches) > 0 {
		c.ProtectBranches = o.ProtectBranches
	}
	if o.JiraBaseURL != "" {
		c.JiraBaseURL = o.JiraBaseURL
	}
	if o.JiraEmail != "" {
		c.JiraEmail = o.JiraEmail
	}
	if o.JiraToken != "" {
		c.JiraToken = o.JiraToken
	}
}

func (c *Config) applyEnv() {
	if v := os.Getenv("WTSWEEP_TARGET"); v != "" {
		c.Target = v
	}
	if b, ok := envBool("WTSWEEP_NO_PR"); ok {
		c.NoPR = b
	}
	if b, ok := envBool("WTSWEEP_NO_JIRA"); ok {
		c.NoJira = b
	}
	if b, ok := envBool("WTSWEEP_SIZE"); ok {
		c.Size = b
	}
	if b, ok := envBool("WTSWEEP_FETCH"); ok {
		c.Fetch = b
	}
	if b, ok := envBool("WTSWEEP_PRUNE_BRANCH"); ok {
		c.PruneBranch = b
	}
	if b, ok := envBool("WTSWEEP_NO_UPDATE_CHECK"); ok {
		c.NoUpdateCheck = b
	}
	if v := os.Getenv("WTSWEEP_PROTECT"); v != "" {
		c.ProtectBranches = splitList(v)
	}
	// Non-secret Jira coordinates may come from env too; the token never does.
	if v := os.Getenv("JIRA_BASE_URL"); v != "" {
		c.JiraBaseURL = v
	}
	if v := os.Getenv("JIRA_EMAIL"); v != "" {
		c.JiraEmail = v
	}
	if v := os.Getenv("JIRA_TOKEN"); v != "" {
		c.JiraToken = v
	}
}

// ResolveJira returns the Jira credentials from the loaded config (which has
// already applied env over file). wtsweep owns these values; it does not read
// another tool's config at runtime.
func ResolveJira(c Config) (base, email, token string) {
	return c.JiraBaseURL, c.JiraEmail, c.JiraToken
}

// Save writes the config to Path() with 0600 (it may hold a token).
func (c Config) Save() (string, error) {
	p := Path()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return p, err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return p, err
	}
	if err := os.WriteFile(p, append(data, '\n'), 0o600); err != nil {
		return p, err
	}
	// WriteFile does not change the mode of an existing file; enforce 0600
	// since the file may hold a token.
	return p, os.Chmod(p, 0o600)
}

func envBool(key string) (bool, bool) {
	v, ok := os.LookupEnv(key)
	if !ok {
		return false, false
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true, true
	case "0", "false", "no", "off", "":
		return false, true
	default:
		return false, false
	}
}

func splitList(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Init writes a default config file, creating parent dirs. It refuses to
// overwrite an existing file unless force is set.
func Init(force bool) (string, error) {
	p := Path()
	if _, err := os.Stat(p); err == nil && !force {
		return p, os.ErrExist
	}
	return Defaults().Save()
}
