package scan

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sync"
	"time"
)

var jiraKeyRe = regexp.MustCompile(`[A-Z]{2,}-\d+`)

// jiraKeyFromBranch extracts the first JIRA key (e.g. AGP-186) from a branch.
func jiraKeyFromBranch(branch string) string {
	return jiraKeyRe.FindString(branch)
}

// jiraClient reads status from a Jira Cloud instance via the REST API.
// Configured through env: JIRA_BASE_URL, JIRA_EMAIL, JIRA_TOKEN.
type jiraClient struct {
	base, email, token string
	http               *http.Client
	mu                 sync.Mutex
	cache              map[string]string
}

// newJiraClient returns a client, or nil when any credential is missing. The
// token is expected to originate from the environment (never a config file);
// callers resolve base/email from config or env.
func newJiraClient(base, email, token string) *jiraClient {
	if base == "" || email == "" || token == "" {
		return nil
	}
	return &jiraClient{
		base:  base,
		email: email,
		token: token,
		http:  &http.Client{Timeout: 8 * time.Second},
		cache: map[string]string{},
	}
}

// status returns the Jira status name for key, or "unknown" on any failure.
func (c *jiraClient) status(key string) string {
	if c == nil || key == "" {
		return ""
	}
	c.mu.Lock()
	if s, ok := c.cache[key]; ok {
		c.mu.Unlock()
		return s
	}
	c.mu.Unlock()

	set := func(v string) string {
		c.mu.Lock()
		c.cache[key] = v
		c.mu.Unlock()
		return v
	}
	url := fmt.Sprintf("%s/rest/api/3/issue/%s?fields=status", c.base, key)
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return set("unknown")
	}
	req.SetBasicAuth(c.email, c.token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return set("unknown")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return set("unknown")
	}
	var payload struct {
		Fields struct {
			Status struct {
				Name string `json:"name"`
			} `json:"status"`
		} `json:"fields"`
	}
	if json.NewDecoder(resp.Body).Decode(&payload) != nil {
		return set("unknown")
	}
	s := payload.Fields.Status.Name
	if s == "" {
		s = "unknown"
	}
	return set(s)
}
