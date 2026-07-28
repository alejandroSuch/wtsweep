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

func TestJiraTokenEnvOnly(t *testing.T) {
	t.Setenv("JIRA_TOKEN", "secret")
	if JiraToken() != "secret" {
		t.Error("JiraToken should read JIRA_TOKEN env")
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
