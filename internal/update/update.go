// Package update does a best-effort, throttled check for a newer release and
// returns a one-line notice. It never blocks for more than a couple seconds,
// caches the result between runs, and is silent on any failure.
package update

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	repo          = "alejandroSuch/wtsweep"
	checkInterval = 24 * time.Hour
	httpTimeout   = 2 * time.Second
)

type cache struct {
	LastCheck int64  `json:"last_check"`
	Latest    string `json:"latest"` // tag, e.g. v0.1.3
}

// Check returns the latest release tag and whether it is newer than current
// (e.g. "0.1.2"). It contacts the network at most once per checkInterval,
// caching between runs; it is silent (available=false) on a dev build or any
// failure. Safe to call from a background goroutine.
func Check(current string) (tag string, available bool) {
	if current == "" || current == "dev" {
		return "", false
	}
	p := cachePath()
	c := readCache(p)
	if time.Since(time.Unix(c.LastCheck, 0)) > checkInterval {
		if latest, ok := fetchLatest(); ok {
			c.Latest = latest
		}
		c.LastCheck = time.Now().Unix() // throttle even on failure
		writeCache(p, c)
	}
	if c.Latest != "" && newer(c.Latest, current) {
		return c.Latest, true
	}
	return "", false
}

// Notice is the multi-line CLI form of Check, or "" when up to date.
func Notice(current string) string {
	tag, ok := Check(current)
	if !ok {
		return ""
	}
	return fmt.Sprintf("update available: %s (you have v%s)\n  go install github.com/%s@latest", tag, current, repo)
}

func fetchLatest() (string, bool) {
	client := &http.Client{Timeout: httpTimeout}
	resp, err := client.Get("https://api.github.com/repos/" + repo + "/releases/latest")
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	var payload struct {
		TagName string `json:"tag_name"`
	}
	if json.NewDecoder(resp.Body).Decode(&payload) != nil {
		return "", false
	}
	return payload.TagName, true
}

// newer reports whether tag (e.g. v0.1.3) is a higher semver than current
// (e.g. 0.1.2). Unparseable parts compare as 0.
func newer(tag, current string) bool {
	a := splitVer(tag)
	b := splitVer(current)
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

func splitVer(v string) [3]int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 { // drop prerelease/build
		v = v[:i]
	}
	var out [3]int
	for i, part := range strings.SplitN(v, ".", 3) {
		if i > 2 {
			break
		}
		out[i], _ = strconv.Atoi(part)
	}
	return out
}

func cachePath() string {
	base := os.Getenv("XDG_CACHE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		base = filepath.Join(home, ".cache")
	}
	return filepath.Join(base, "wtsweep", "update.json")
}

func readCache(p string) cache {
	var c cache
	if p == "" {
		return c
	}
	if data, err := os.ReadFile(p); err == nil {
		json.Unmarshal(data, &c)
	}
	return c
}

func writeCache(p string, c cache) {
	if p == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	if data, err := json.Marshal(c); err == nil {
		os.WriteFile(p, data, 0o644)
	}
}
