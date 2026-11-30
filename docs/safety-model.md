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

## Data-branch dashboard

The new `snapforge-dashboard` path uses the operator App's Contents read and
Actions read/write permissions, never the publisher credential or a CLI login.
Its private key stays backend-only and installation tokens expire and refresh in
memory. A missing or invalid key prevents startup; App, installation and
repository identity are verified before the listener opens. Operator dispatches
are fixed workflows on `gha`, not workflow names or refs supplied by the browser.

Publish the container port only on host loopback and configure the exact Host
allowlist. Mutation requests require same-origin and strict-cookie CSRF checks,
then a fresh trusted snapshot. Stale and untrusted snapshots remain read-only.
There is no Tailscale identity or capability dependency and no write-actions
override on this path. The configured `operator` handle is the human audit actor,
not a header supplied by the browser. Stable request IDs collapse duplicate
submissions and bind later snapshot outcomes to the original request.

`decision.yml` rejects every triggering actor other than `snapforge-operator[bot]`;
the publisher independently enforces that actor and user ID. The decision worker
rechecks the proposal's complete subject, lineage, expected binding and expiry at
a verified data head. A stale or expired binding cannot authorize an apply job.
A replayed terminal request returns its original outcome instead of being
re-evaluated against changed policy. Proposal approval keeps its repair parent,
and a retry creates a `retry_of` link rather than mutating the failed repair.
Revision requires guidance, a bound base and a remaining iteration; it dispatches
repair only after the decision is published. Retry starts a fresh linked repair
at iteration zero. Repair routing uses the job's scoped `GITHUB_TOKEN`, never the
operator or target-write credential, and the agent image must be GHCR digest-pinned.

The publisher rechecks the intent at the data head and commits a reservation.
The decision workflow confirms the published event before calling the reusable
apply job with the same operator App provenance. Apply verifies the reserved
request, verb, binding and expiry before any target read or write.
The `target-writes` environment supplies `SNAPFORGE_TARGET_PAT` only to that
trusted effect step. An absent credential records **skipped: no write
credential**. Reruns are restricted to the original `run_attempt == 1` and re-read
attempt and head live; cancellation also re-reads both before its POST. FYI uses
the existing participation-aware notifier: the issue's `created_at` drives the
24-hour cooldown, and any existing `clwsgruk` authorship, assignment, mention,
comment or review closes the effect without a write. A replayed terminal apply
request with a confirmed outcome performs no further target calls. After a
missing receipt, another controller run reads GitHub to confirm the bound
effect. Only the attempt recorded at reservation can perform the write. An
unconfirmed result leaves the approval available for reconciliation.

Automatic effects use a dedicated workflow authenticated as the controller's
GitHub Actions bot. They can request a first-attempt failed-job rerun or post a
participation-aware FYI. An automatic FYI verifies the issue or unmerged pull
request is still open immediately before posting. The publisher must confirm
admission for that exact run and attempt before the `target-writes` job starts.
Reconciliation reads GitHub for evidence of the original effect. Automatic runs
have no approval, cancellation, staging or PR permissions.

PR apply requires the matching approved decision and the exact current proposal
review. The existing remediation submitter re-reads the upstream base and staging
commit, then searches for a PR with the exact fork commit and target base ref.
If the create response is ambiguous, the worker searches GitHub for that same
PR and uses its URL for the receipt. The worker leaves an unobserved effect
available for reconciliation. A changed proposal binding prevents submission.

Every snapshot is bound to the resolved data-head SHA. A trusted head has the
publisher bot as its top-level author (user ID 363120791 and the matching noreply
email), `web-flow` as its top-level committer (user ID 19864447 with
`noreply@github.com`), and a GitHub-verified signature. A mismatch produces a
visible warning and disables actions without hiding the public data. GitHub
failures disable actions as well: a cached snapshot is marked stale, while an
initial failure returns no invented projection.

Author metadata can be set by any API caller; this check is only a consistency and
tamper signal. The actual write guarantee is the `data-publisher-only` ruleset,
which allows only publisher App 5993255 to update `refs/heads/data` and was
verified live when an administrator's push was rejected.

## Legacy dashboard authorization

The proxy must overwrite identity and capability headers and match trusted CIDRs.
Mutations require the exact configured approver or the app capability specified
by `dashboard-decision-capability` from Tailscale Serve. Both require same origin
and a strict-cookie CSRF token. The audit record identifies capability-based
decisions by capability name. Bind the HTTP server to loopback
and configure Serve to forward the capability with `--accept-app-caps`. Scope the
tailnet grant to the intended devices and destination. The capability setting is
empty by default.

[Runtime tuning](hermes-runner.md#runtime-tuning) permits only bounded model/resource
options, never isolation or credential settings. Manual discovery uses the same write
policy and approvals as scheduled work.

## Evidence

### Public GitHub Actions artifacts

The controller repository and its logs, artifacts and data branch are public.
Discovery, batch and reconcile producers treat upstream API and log text as
untrusted. They recursively redact credentials in every JSON value, including
typed slices and nested job evidence, remove credentialed or non-GitHub links,
and bound diagnostic text. Detailed batch evidence is digest-bound to its typed
envelope. Unexpected worker output becomes a non-terminal worker-error result
with incomplete repositories, never a claimed observation. Missing batches and
incomplete repositories cannot resolve previous findings.

Monitor jobs use only the per-job `GITHUB_TOKEN` for public GitHub reads, check
out with `persist-credentials: false`, and receive no target-write credential.
Artifact names are scoped by run, attempt and batch. Repair/apply routing is
retained as redacted data but is not dispatched by the monitor.

Repair uses the same public-artifact posture. The rootless OpenCode container
has a read-only root filesystem, no capabilities and no-new-privileges; only the
workspace (with `.git` read-only) and its private output are mounted. An
internal Podman network connects the editor to a trusted OpenRouter gateway and
an allowlisted package mirror proxy. The provider key is mounted read-only
into the gateway alone. The Podman CLI receives a scrubbed environment
and refuses Docker or remote-Podman socket configuration. Agent transcripts and
provider error streams stay out of artifacts; validator logs are redacted and
bounded before their digests enter a candidate bundle. Validation commands run
outside that container against a fresh candidate tree, with an explicit process
environment allowlist and a private home.

### Legacy local evidence

DBOS stores workflow/step outcomes; application records hold classifications,
proposals, decisions and [action history](action-history.md). Large outputs use the
bounded artifact store. Success requires verifying remote effects and served assets.

Shared artifacts retain every execution's pin and the longest expiry. Publication,
retention and collection are serialized across processes using the artifact root's
permanent `.lifecycle.lock`; all mutations must use the artifact store on a local
volume supporting advisory locks. Never remove that lock file while services run.
