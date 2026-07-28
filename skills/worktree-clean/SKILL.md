---
name: worktree-clean
description: Safely clean up merged/stale git worktrees across a repo or a directory of repos using the wtsweep CLI. Scan, review the plan, then remove only what is recoverable.
---

# worktree-clean

A portable playbook for any coding agent (not tied to one runner) to reclaim
disk from finished git worktrees without destroying work. It drives the
`wtsweep` CLI, which is designed for non-interactive use (`--json` to stdout,
diagnostics to stderr, stable exit codes). See `AGENTS.md` in the wtsweep repo
for the full CLI contract.

## When to use

The user wants to clean up worktrees ("remove merged worktrees", "free up disk
from old branches", "tidy my worktrees") under a repo or a folder of repos.

## Verdicts (how wtsweep classifies each worktree)

- `safe`   - clean, pushed, and merged (or PR merged/closed). Recoverable; fine to remove.
- `review` - clean and pushed but not merged. Removable, but confirm intent.
- `unsafe` - uncommitted or unpushed work. Never remove without explicit consent.
- `locked` - primary worktree or a protected branch. Never removable.

## Procedure

1. Scan. For an accurate merged-check add `--fetch` (does `git fetch --prune`
   first; slower). `--no-pr`/`--no-jira` skip enrichment for speed.
   ```
   wtsweep scan <dir> --json
   ```

2. Report to the user what is `safe` (and, separately, `review`) with counts
   and, if useful, sizes (`--size`, slower). Do not act yet.

3. Preview the removal (mutates nothing) and show the plan:
   ```
   wtsweep remove --dir <dir> --verdict safe --dry-run --json
   ```

4. On explicit approval, remove. Selector mode requires `--verdict`. Use `--yes`
   for non-interactive runs. Add `--prune-branch` to also delete the local
   branch of each merged worktree.
   ```
   wtsweep remove --dir <dir> --verdict safe --prune-branch --yes --json
   ```
   Or remove specific paths: `wtsweep remove <path>... --yes --json`.

## Rules

- Always dry-run first for any removal you did not compute yourself.
- Exit code `4` with `code: "unsafe_refused"` means the selection has
  uncommitted/unpushed work. Stop and report; do NOT retry with `--force`
  unless the user explicitly accepts losing that work.
- Branch on the JSON `error.code` (stderr) and on exit codes, not on message
  text. Exit codes: `0` ok, `2` usage, `3` not found, `4` refused, `5` partial.
- `--older-than 30d|2w|6h` narrows a sweep to stale worktrees.

## Installing this skill

It is plain Markdown: point any agent framework at this file. For Claude Code,
symlink it into your skills dir:
`ln -s "$PWD/skills/worktree-clean" ~/.claude/skills/worktree-clean`.
