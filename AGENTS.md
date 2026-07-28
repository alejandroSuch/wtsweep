# Using wtsweep as an agent

wtsweep classifies git worktrees and removes the safe ones. It is designed for
non-interactive use. Prefer `scan` + `remove`; never invoke `tui` (it refuses
without a TTY and exits 4).

## Contract

- Machine output: pass `--json`. JSON goes to **stdout**; diagnostics and
  errors go to **stderr**. stdout stays clean JSON.
- Errors (stderr, under `--json`): `{"error":{"code","message","hint?","input?"}}`.
  Branch on `code`, not on message text.
- Exit codes: `0` ok, `2` usage, `3` target not found, `4` refused (unsafe
  without `--force`, or tui without a TTY), `5` partial failure.

## Verdicts

`safe` (clean+pushed+merged/PR-closed), `review` (clean but unmerged),
`unsafe` (uncommitted/unpushed — never removed without `--force`), `locked`
(primary or protected branch — never removable).

## Recommended flow

1. Classify:
   ```
   wtsweep scan <dir> --json
   ```
   Add `--no-pr` to skip GitHub lookups (faster, offline). `--size` computes
   on-disk size but is slow on large trees; leave it off unless you need MB.

2. Preview a removal (mutates nothing):
   ```
   wtsweep remove --dir <dir> --verdict safe --dry-run --json
   ```
   Inspect `results[].status == "would-remove"`.

3. Apply. Selector mode requires an explicit `--verdict`. Use `--yes` to skip
   the confirmation (required for non-interactive runs):
   ```
   wtsweep remove --dir <dir> --verdict safe --yes --json
   ```
   Or remove specific paths:
   ```
   wtsweep remove <path>... --yes --json
   ```
   Add `--prune-branch` to also delete the local branch of each merged
   worktree. Add `--fetch` (to scan or remove) for an accurate merged check via
   `git fetch --prune` first; it is slower and mutates remote-tracking refs.

## Rules

- Always `--dry-run` first for a removal you did not compute yourself.
- Never pass `--force` to clear an `unsafe` verdict unless the user explicitly
  accepts losing uncommitted/unpushed work. Exit `4` with code
  `unsafe_refused` means: stop and report, do not retry with `--force`.
- Flags and positionals may be interspersed (`scan . --json` works).
- PR and Jira enrichment are on by default; disable with `--no-pr` / `--no-jira`
  (both degrade to no-ops when gh/token are absent). `--size` is opt-in (slow).
- Auth: `gh` uses its own login for PR state. Jira reads `JIRA_BASE_URL`,
  `JIRA_EMAIL`, `JIRA_TOKEN` from the config file or env.
