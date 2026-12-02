# Safety model

## Target-write admission

Only trusted stages in the `target-writes` environment receive
`SNAPFORGE_TARGET_PAT`. A missing credential records **skipped: no write
credential**. Each effect independently checks its action-specific policy and
the exact published request reservation before opening a target client.

The publisher App advances only the protected `data` branch. The dashboard
uses a separate operator App. Agent and validation processes receive only
the inputs needed for repair and its parity checks.

## Classification and recovery

[Incomplete, conflicting or non-authoritative evidence](classifiers.md) requires
review. An authoritative transient classification stays transient after retry
exhaustion. A guarded rerun requires the failed first attempt and matching live
head. Cancellation re-reads the bound run before requesting the effect.

## Participation-aware notifications

The FYI effect checks the target's age, comments and prior participation with
fresh GitHub reads. Existing operator participation or the 24-hour cooldown
closes the effect.

## Remediation and pull requests

Validation binds the candidate patch to its pinned base. An operator approval
binds the exact staged proposal and its validation result. The PR effect rechecks
the bound commits before opening a PR. The workflow uses an exact matching
existing PR to reconcile a lost response. Operator revisions retain the repair's
iteration budget. A retry creates a linked repair with a fresh budget.

## Dashboard authorization

`snapforge-dashboard` uses the operator App's Contents read and
Actions read/write permissions, never the publisher credential or a CLI login.
Its private key stays backend-only and installation tokens expire and refresh in
memory. A missing or invalid key prevents startup; App, installation and
repository identity are verified before the listener opens. Operator dispatches
are fixed workflows on `gha`, not workflow names or refs supplied by the browser.

Publish the container port only on host loopback and configure the exact Host
allowlist. Mutation requests require same-origin and strict-cookie CSRF checks,
then a fresh trusted snapshot. Stale and untrusted snapshots remain read-only.
The configured `operator` handle supplies the human audit actor. Stable request
IDs collapse duplicate submissions and bind later snapshot outcomes to the original request.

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
Artifact names include their run and attempt. The monitor routes automatic repair
reservations after exact coverage publication.

Repair uses the same public-artifact posture. The non-root OpenCode container
has a read-only root filesystem, no capabilities and no-new-privileges; only the
workspace (with `.git` read-only) and its private output are mounted. An
isolated Docker bridge connects the editor to a trusted OpenRouter gateway and
an allowlisted package mirror proxy. The provider key is mounted read-only
into the gateway alone. The trusted worker uses the runner's local Docker socket
with a scrubbed environment and keeps the socket outside the agent container. Agent transcripts and
provider error streams stay out of artifacts; validator logs are redacted and
bounded before their digests enter a candidate bundle. Native validators run against the exact candidate in a disposable LXD VM.
The VM has a dedicated network and receives only the candidate source and
trusted validator tools. Snapcraft builds use LXD within that VM.
