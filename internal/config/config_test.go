package config

import (
	"path/filepath"
	"testing"
)

func TestLoadEnvOverrides(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // no file: pure defaults + env
	t.Setenv("WTSWEEP_TARGET", "/repos")
	t.Setenv("WTSWEEP_NO_PR", "true")
	t.Setenv("WTSWEEP_PROTECT", "main, release/*, ")

	cfg := Load()
	if cfg.Target != "/repos" {
		t.Errorf("target = %q, want /repos", cfg.Target)
	}
	if !cfg.NoPR {
		t.Error("no_pr should be true from env")
	}
	want := []string{"main", "release/*"}
	if len(cfg.ProtectBranches) != len(want) {
		t.Fatalf("protect = %v, want %v", cfg.ProtectBranches, want)
	}
	for i := range want {
		if cfg.ProtectBranches[i] != want[i] {
			t.Errorf("protect[%d] = %q, want %q", i, cfg.ProtectBranches[i], want[i])
		}
	}
}

func TestJiraTokenFromEnv(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // no file: env only
	t.Setenv("JIRA_TOKEN", "secret")
	t.Setenv("JIRA_BASE_URL", "https://x.atlassian.net")
	t.Setenv("JIRA_EMAIL", "me@x.com")
	base, email, token := ResolveJira(Load())
	if base != "https://x.atlassian.net" || email != "me@x.com" || token != "secret" {
		t.Errorf("got (%q,%q,%q)", base, email, token)
	}
}

func TestJiraTokenFromFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	c := Config{JiraBaseURL: "https://b.atlassian.net", JiraEmail: "a@b.com", JiraToken: "tok"}
	if _, err := c.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}
	base, email, token := ResolveJira(Load())
	if base != "https://b.atlassian.net" || email != "a@b.com" || token != "tok" {
		t.Errorf("loaded from file: (%q,%q,%q)", base, email, token)
	}
}

func TestInitRefusesOverwrite(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	p, err := Init(false)
	if err != nil {
		t.Fatalf("first init: %v", err)
	}
	if want := filepath.Join(dir, "wtsweep", "config.json"); p != want {
		t.Errorf("path = %q, want %q", p, want)
	}
	if _, err := Init(false); err == nil {
		t.Error("second init without force should refuse")
	}
	if _, err := Init(true); err != nil {
		t.Errorf("init with force should overwrite: %v", err)
	}
}
