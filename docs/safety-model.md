# Safety model

## Default posture

GitHub writes are disabled unless enabled by `SNAPCRAFTERS_MONITOR_WRITE_ACTIONS=true`,
YAML `write-actions`, or an explicitly confirmed dashboard override. The switch gates
reruns, comments, fork creation, staging pushes and PR submission; it never bypasses
per-action guards. Keep writes disabled when authorization is unclear.

Agent containers and validation execution have no GitHub credentials. The private
`clwsgruk/workspace` repository owns live credentials, deployment and operator policy.

## Classification and recovery

[Job-level classification](classifiers.md) requires review for incomplete, conflicting
or non-authoritative evidence. Authoritative transient and blocked results bypass both agents.
Retry exhaustion cannot turn a transient failure into a repository defect.

One automatic failed-job rerun is allowed per finding. Before writing, recovery
rereads the repository/run/attempt/head SHA and requires a completed failure. A
later attempt prevents a duplicate request; cancelled runs are not automatically
rerun. Successful requests use a finding-specific deduplication key. Further reruns
require operator confirmation.

The full-workflow rerun control on a failed automatic-rerun execution permits
failed or cancelled runs, retaining attempt/head checks. Pages recovery follows
[deployment-state guards](classifiers.md#pages-state-aware-recovery), never cancellation
or source repair.

## Participation-aware notifications

A configured user may receive one `FYI @<user>` comment per finding, subject to a
24-hour cooldown. The notifier rereads the issue/PR, comments, reviewers and reviews.
It abstains if the user authored, was assigned, mentioned, requested as reviewer,
reviewed or commented. Successful comments are deduplicated.

## Remediation and pull requests

Only authoritative non-transient findings enter remediation, after validator/tool
preflight. The isolated agent edits a worktree; the runner derives the patch.
All configured validators must pass before the authenticated harness applies the
patch to the recorded base, commits it and pushes a finding-specific fork branch.
Staging does not create a PR.

A proposal binds base SHA, patch hash, validation hash and staging commit. Submission
requires an authenticated approval with the proposal's nonce and binding. The
harness rereads both target and staging branches immediately before opening the
PR; changed commits fail closed. Rejection stops work; revision requests repeat
agent/validation within the [iteration limit](remediators.md#agent-repair-lifecycle).

## Dashboard authorization

The reverse proxy must overwrite the identity header and match explicit trusted
proxy CIDRs. Mutations require the exact configured approver plus same-origin,
strict-cookie CSRF protection. Direct requests, untrusted forwarding, invalid
identity/token or an unset approver fail closed.

Runtime tuning permits only model, CPU, memory, process limit and timeout. The
runner validates bounded resource values and applies them to a copy of its host
profile. Images, commands, networks, capabilities and credential mounts are not
tunable. Immediate discovery uses the same write policy and downstream approvals
as scheduled work.

## Evidence

DBOS stores workflow/step outcomes; application records retain classifications,
proposals, decisions and [action history](action-history.md). Large outputs belong
in the bounded artifact store. Verify remote effects and served assets before
claiming a rerun, comment, branch, PR or deployment succeeded.
