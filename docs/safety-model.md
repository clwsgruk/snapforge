# Safety model

## Default posture

GitHub writes default to disabled. Enable via `SNAPFORGE_WRITE_ACTIONS=true`,
YAML `write-actions`, or a confirmed dashboard override. This gates reruns, comments,
forks, staging and PRs without bypassing action-specific guards. Unclear authorization
means writes stay disabled.

Remediation rechecks write policy at agent invocation, staging and approved PR
submission, including after queue/approval waits. Comments and reruns also renew
write admission at the start of each durable mutation-step attempt, including
retries. An admitted attempt may finish if policy closes during its reads or
mutation. Completed journaled step results replay without new mutations.

Agent containers and validation execution have no GitHub credentials. The private
`clwsgruk/workspace` repository owns live credentials, deployment and operator policy.

## Classification and recovery

[Incomplete, conflicting or non-authoritative evidence](classifiers.md) requires review.
Authoritative transient/blocked results bypass both agents; retry exhaustion never
turns a transient failure into a source defect.

One automatic failed-job rerun is allowed per finding for ordinary transient
failures. Recovery rereads repository, run, attempt and head SHA, requires a
completed failure, and stops on a later attempt. A cancelled run is eligible only
when its check-run annotation authoritatively identifies GitHub's maximum job
execution timeout. Those timeout retries and exact Snapcraft internal
`BadRequest()` service failures bypass the per-finding allowance.
Successful ordinary requests are deduplicated by finding; further reruns require
confirmation.

The operator's full rerun control on a failed automatic-rerun execution accepts
failed/cancelled runs with the same attempt/head guards. Pages uses
[deployment-state recovery](classifiers.md#pages-state-aware-recovery), never cancellation or repair.

## Participation-aware notifications

One `FYI @<user>` comment is allowed per finding with a 24-hour cooldown and
deduplication. Fresh issue/PR, comment and review reads must show no participation:
authoring, assignment, mention, review request, review or comment.

## Remediation and pull requests

Only authoritative non-transient findings with available validators/tools enter
repair. The agent edits a worktree; the runner derives a patch. All validators must
pass before the harness applies it to the recorded base and pushes a finding-specific
fork branch. Staging does not create a PR.

Staging copies and verifies the stored patch, uses a fresh checkout, and binds the
branch to base and result tree. Retries reuse only matching commits; concurrent branch
creation fails closed rather than overwriting another change.

An operator retry of a terminal validation rejection or runner-invocation
failure on a retry requires the finding to remain open, write actions enabled,
available validators, and no active proposal. Runner failures after staging
are excluded. It starts one idempotent successor for that execution and
rechecks write policy at the existing agent, staging and submission gates.

A proposal binds base SHA, patch hash, validation hash and staging commit. PRs require
authenticated, nonce-bound approval and fresh target/staging commit checks; changes
fail closed. Rejection stops work; revision repeats agent/validation within the
[iteration limit](remediators.md#agent-repair-lifecycle).

## Dashboard authorization

The proxy must overwrite identity and capability headers and match trusted CIDRs.
Mutations require the exact configured approver, same origin and a strict-cookie
CSRF token. With `dashboard-decision-capability` set, the action decision endpoint
also accepts that app capability from Tailscale Serve. The audit record identifies
capability-based decisions by capability name. Bind the HTTP server to loopback
and configure Serve to forward the capability with `--accept-app-caps`. Scope the
tailnet grant to the intended devices and destination. The capability setting is
empty by default.

[Runtime tuning](hermes-runner.md#runtime-tuning) permits only bounded model/resource
options, never isolation or credential settings. Manual discovery uses the same write
policy and approvals as scheduled work.

## Evidence

DBOS stores workflow/step outcomes; application records hold classifications,
proposals, decisions and [action history](action-history.md). Large outputs use the
bounded artifact store. Success requires verifying remote effects and served assets.

Shared artifacts retain every execution's pin and the longest expiry. Publication,
retention and collection are serialized across processes using the artifact root's
permanent `.lifecycle.lock`; all mutations must use the artifact store on a local
volume supporting advisory locks. Never remove that lock file while services run.
