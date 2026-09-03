# Safe workflow actions

This is the implementation-facing safety contract. The live operator policy is
maintained alongside the Hermes deployment in the private
`clwsgruk/workspace` repository.

The pipeline is collect → classify → decide → act → recollect → snapshot. The
classifier may recommend an action, but it never performs one. Only the action
application service can write to GitHub, and it always validates the plan
against the latest complete observation and completed-action ledger.

Cancellation propagates through every scheduled `gh` and Codex subprocess. If
a GitHub write is interrupted after invocation, its remote result cannot be
proven locally; the action is recorded as `indeterminate` and its dedupe key
blocks automatic retry until an operator verifies the outcome.

## Write boundaries

- Default: dry-run/read-only.
- `--write-actions`: exact guarded rerun, workflow enable, or testing issue
  comment. The service equivalent is `SNAPCRAFTERS_MONITOR_WRITE_ACTIONS=true`.
- `--write-prs`: remediation or canonical workflow-filename PRs only.
- A write flag is necessary but not sufficient; interactive operator approval
  or narrow scheduled authorization is also required.
- No flag authorizes a different write family.

## Allowlisted workflow actions

Reruns use only
`POST /repos/{repo}/actions/runs/{run_id}/rerun-failed-jobs`. The repository,
run, attempt, workflow role, and endpoint must match current observation data.
The ordinary first rerun is budgeted and deduplicated. Recognized recurring
service failures and six-hour timeout policy remain constrained by exact
evidence and per-plan dedupe.

Workflow enablement uses only the observed canonical workflow path/ID for a
currently disabled Update workflow in a Tokenator repository. It cannot use an
independently supplied alternate ID.

Testing issue comments use the exact endpoint for a currently open observed
issue, exact body `FYI @jnsgruk`, and dedupe key
`testing-issue-comment:{repo}:{number}`.

Generic exit-code lines, malformed agent JSON, stale inventory, unknown repos,
unexpected endpoints, deterministic recipe contradictions, and exhausted
budgets fail closed without invoking `gh`.

The special Update step flake rule matches the exact case-sensitive
`update-script` step name, tolerates Unicode spacing, requires exit code 1, and
is rejected when evidence shows a deterministic `snapcraftctl set-version`
failure.

## PR actions

Remediation PRs require a validated `remediation-pr-needed` plan, duplicate
checks before push, the supplied or live-confirmed base branch, the smallest
evidence-backed change, meaningful verification, a signed clwsgruk commit, and
an `@jnsgruk` review request. Weak or speculative fixes remain dashboard-only.

Filename remediation accepts only known legacy workflow aliases, renames to the
canonical `.yml` path, updates matching README badge/link references, checks
duplicates, and commits with `[skip ci]`. It must not alter workflow contents.

## Verification

```bash
go test ./...
go vet ./...
go run ./cmd/snapcrafters-monitor act --dry-run --state-dir /tmp/snap-monitor plan.json
```

Do not claim a rerun, comment, branch, PR, or deployment unless its real output
has been checked.
