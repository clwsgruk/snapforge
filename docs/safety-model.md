# Safety model

This document describes the safety boundaries implemented by the application.
The live operator policy, credentials, and deployment procedure belong to the
private `clwsgruk/workspace` repository.

## Default posture

The monitor is GitHub-read-only unless `write-actions` is enabled through
`SNAPCRAFTERS_MONITOR_WRITE_ACTIONS=true`, current YAML configuration, or an
explicitly confirmed dashboard override. The revisioned dashboard mutation uses
the same trusted-proxy identity, exact-approver, same-origin, and CSRF checks as
other controls. That switch gates GitHub reruns,
participation-aware comments, fork creation, staging pushes, and pull-request
submission. It does not bypass the action-specific checks described below.

Keep writes disabled during local development, preflight, and any deployment
whose authorization is unclear. Agent and validation containers never receive
GitHub credentials.

## Classification and recovery

Each repository scan stores an observation and publishes findings. Deterministic
or agent classifiers produce immutable classifications; non-authoritative
results wait for a bound dashboard decision before the workflow proceeds.

An authoritative transient classification may request one automatic failed-job
rerun. Immediately before writing, the recovery service reads the GitHub run and
requires the observed repository, run ID, attempt, head SHA, completed state,
and failure conclusion still to match. A later attempt is treated as an already
completed request, and a cancelled run is not automatically rerun. A successful
automatic rerun is recorded under a finding-specific deduplication key. A
persisting transient finding retains its evidence-backed classification and
requires an operator decision before another rerun; exhausting the allowance
never turns a transient or unknown failure into a non-transient one.

Snapcraft's `snapcraft internal error: ServerError()` is classified as transient
by the deterministic service-error rule, without invoking the classification or
remediation agent. Evidence is collected from failed jobs in the exact observed
attempt, not successful matrix jobs. Each failed job retains its own bounded
excerpt and source URL, with terminal diagnostics protected from earlier noise.

An authenticated operator can request a full rerun from a failed automatic-rerun
execution. The live run must still be failed or cancelled; the attempt and
head-SHA checks remain in force. This path is deliberately distinct from
automatic recovery.

## Participation-aware notifications

The configured notification user may receive one `FYI @<user>` comment on an
observed issue or pull request after a 24-hour cooldown. Before commenting, the
notifier rereads the item and its comments, plus reviewers and reviews for pull
requests. It does nothing when the user has already authored, been assigned,
been mentioned, been requested as a reviewer, reviewed, or commented. Successful
comments are deduplicated per finding.

## Remediation and pull requests

Only an authoritative non-transient classification can enter remediation. The
isolated agent leaves changes in a worktree; the runner derives the patch, and
the configured validators must complete before the monitor stages anything.
The authenticated monitor process applies the patch to the recorded base SHA,
creates or reuses the configured fork, commits the result, and pushes a
finding-specific branch. Staging does not create a pull request.

The resulting proposal binds the base SHA, patch hash, validation hash, and
staging commit SHA. Pull-request submission waits for an authenticated dashboard
approval carrying the proposal's nonce and binding. Immediately before creating
the pull request, the monitor verifies that both the target default branch and
the staging branch still point to the bound commits. A changed branch fails
closed. Rejected proposals stop; revision requests may run another agent and
validation attempt, up to the configured workflow limit.

## Dashboard authorization

The reverse proxy must overwrite the configured identity header and be trusted
by explicit proxy CIDRs. Mutating dashboard requests require the exact configured
approver identity and a same-origin, strict-cookie CSRF token. Direct requests,
untrusted forwarding addresses, missing or invalid tokens, and an unset approver
fail closed.

Agent runtime tuning uses the same authorization checks. Only model, CPU, memory,
process limit, and timeout are editable; resource limits must remain positive and
bounded. The dedicated runner validates these fields again and applies them to a
copy of its host-owned profile. Its image, executable command, network, capability
allowlist, and credential mounts cannot be supplied or changed by dashboard tuning.

An authenticated operator may also start an immediate repository-discovery run.
That control schedules the same inventory and repository workflows as the hourly
collector; it does not bypass the configured write-actions policy or downstream
approval gates.

## Operational evidence

DBOS records durable workflow and step outcomes, while the application store
records classifications, proposals, decisions, and action audit entries. Large
agent and validation outputs live in the bounded artifact store.

Do not claim a rerun, comment, branch, pull request, or deployment from intent or
local output alone. Confirm the remote result or the live deployed asset.
