package main

import (
	"encoding/json"
	"os"

	"github.com/asuch/wtsweep/internal/config"
)

// cmdSchema prints a machine-readable description of the tool's output and
// contract so an agent can introspect it without external docs.
func cmdSchema() int {
	doc := map[string]any{
		"version": version,
		"commands": map[string]string{
			"scan":   "classify worktrees; --json for structured output, --quiet for bare paths",
			"remove": "remove worktrees by path or by --dir/--verdict selector; --dry-run, --force, --yes",
			"tui":    "interactive cleanup (TTY only)",
			"config": "path|show|init",
			"schema": "this document",
		},
		"verdict": map[string]string{
			"safe":   "clean, pushed, and merged (or PR merged/closed) - removable",
			"review": "clean and pushed but not merged - removable with intent",
			"unsafe": "uncommitted or unpushed work - removed only with --force",
			"locked": "primary worktree or protected branch - never removable",
		},
		"scan_output": map[string]any{
			"type": "array of repo objects",
			"repo": map[string]string{
				"name": "string", "path": "string", "worktrees": "array of worktree",
			},
			"worktree": map[string]string{
				"repo": "string", "path": "string", "branch": "string",
				"is_primary": "bool", "dirty": "bool", "unpushed": "int",
				"merged": "bool", "pr_state": "merged|closed|open|none",
				"pr_number": "int", "jira_key": "string", "jira_status": "string",
				"age_days": "int", "reclaim_mb": "int", "verdict": "string",
				"reasons": "array of string",
			},
		},
		"remove_output": map[string]any{
			"results": "array of {path, branch, verdict, status, error?}",
			"status":  "removed|would-remove|failed",
			"note":    "optional string (e.g. dry-run)",
		},
		"error_output": map[string]string{
			"shape": `{"error": {"code": string, "message": string, "hint"?: string, "input"?: string}}`,
			"where": "stderr (stdout stays clean JSON)",
		},
		"exit_codes": map[string]int{
			"ok": exitOK, "usage": exitUsage, "not_found": exitNotFound,
			"refused": exitRefused, "partial": exitPartial,
		},
		"env": map[string]string{
			"WTSWEEP_TARGET":  "default scan target (overrides config)",
			"WTSWEEP_NO_PR":   "skip gh PR lookups by default (1/true/yes)",
			"WTSWEEP_NO_JIRA": "skip Jira status lookups by default",
			"WTSWEEP_SIZE":    "compute on-disk size by default",
			"WTSWEEP_PROTECT": "comma-separated branch globs to lock",
			"JIRA_BASE_URL":   "e.g. https://your.atlassian.net (config or env)",
			"JIRA_EMAIL":      "account email for the API token (config or env)",
			"JIRA_TOKEN":      "Atlassian API token (config key jira_token or env)",
		},
		"config": map[string]any{
			"path":       config.Path(),
			"precedence": "flag > env > config file > default",
			"note":       "config file is written 0600 as it may hold jira_token",
		},
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.Encode(doc)
	return exitOK
}
