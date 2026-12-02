# GitHub Actions pipeline

Snapforge observes the repositories in the Tokenator inventory, records
classification and recovery outcomes, and validates repair candidates with
parity validators. The controller repository's trusted workflow ref is `gha`.
The publisher App commits redacted records to `refs/heads/data`. The local
dashboard renders the projection at that exact commit.

## Workflow roles

| Workflow | Work |
| --- | --- |
| `ci.yml` | Check source and Actions dependency pins, then publish the dashboard's `latest` image on pushes to `gha` after the dashboard checks pass. |
| `monitor.yml` | Fetch inventory once, run parallel repository batches, and reconcile coverage against the immutable manifest. |
| `classify.yml` | Classify an inconclusive failed attempt using the isolated read-only OpenCode profile, then publish the typed verdict. |
| `decision.yml` | Bind and publish an operator decision, then check the reserved effect or dispatch the reserved repair. |
| `apply.yml` | Revalidate or reconcile the reserved effect against GitHub and publish a receipt. |
| `auto-apply.yml` | Admit a rerun or FYI from a published scan reservation, then apply or reconcile it and publish the result. |
| `repair.yml` | Admit a reserved repair, run the isolated agent and validators, publish the validated evidence, then stage its exact tree. |
| `sweep.yml` | Reconcile unfinished operations against Actions run attempts and record outcomes for missing worker results. |
| `measure.yml` | Measure data-branch growth and snapshot fetch time weekly. |
| `publish-state.yml` | Drain retained envelopes, atomically publish records and projection, and confirm the caller's event when supplied. |
| `release.yml` | Package the worker and dashboard binaries and publish the dashboard and repair-agent images. |

The monitor is scheduled hourly at minute 17 UTC, best effort. Retries reuse
the original inventory manifest. An incomplete repository retains its previous
findings until a complete observation can resolve them. The dashboard polls
every minute and flags overdue scans after two hours without a completed scan.

Actions jobs and named steps follow the worker's command phases. The worker
validates requests, decides eligibility, and emits typed outcomes. GitHub
Actions schedules matrices, transfers artifacts, and scopes credentials.
Repair and classification share runner setup, with independent provider
gateway startup steps. Worker log groups describe iterations and validation
inside a phase.

## Decisions and recovery

The dashboard dispatches fixed workflows as the operator App and correlates
the resulting operations by request ID. The publisher checks run provenance
independently. A decision records the exact intent and reserves the follow-up
operation before execution. A later receipt or typed failure shows the effect's
outcome. The `target-writes` environment provides `SNAPFORGE_TARGET_PAT` only to
a trusted target-write step. Without the credential, that step records a skip.

Repairs keep a link to the source finding and immutable Actions attempts.
Validation checks the exact candidate against its pinned base. Operator
revision consumes the remaining iteration budget, while retry creates a linked
operation with a new budget. Proposal approval binds the recorded candidate
and staging commit.

The publisher rereads the data head before committing. A concurrent writer
must use the resulting head, and an ambiguous response is reconciled by looking
up receipts. Operation identity and event digest keep retries idempotent.
When a follow-up requires a specific event, `snapforge state confirm` checks
its accepted audit receipt at a verified data commit. The receipt must match
the repository, run ID, and attempt that produced the envelope.
The sweep inspects incomplete operations and lets a retained worker outcome
take precedence over inferred recovery.

Automatic effects carry each envelope's producing attempt through publication.
The apply step requires a confirmed admission for the executing attempt.
When an authorized rerun reuses an earlier admission, the reconciliation step
reads the existing remote result.

## Releases

CI publishes `ghcr.io/clwsgruk/snapforge-dashboard:latest` after source checks,
race tests, visual tests, and action-pin checks pass on a push to `gha`.
The publishing job rechecks the branch head before
moving the tag, so a rerun of a superseded revision leaves it in place. CI
and versioned releases share one queue for dashboard and agent image builds.

CI runs `snapforge-ci check-action-pins` from the checkout to validate
workflow and composite references. The release workflow builds the same tool
from the requested revision. Its release commands check push CI and tag
eligibility, validate both binaries and the image digests, and confirm the
published assets.

Dispatch `release.yml` from a commit on `gha` with successful push CI and
provide a new stable version tag. Release packaging also requires the native
repair fixture to pass on that revision. The fixture runs separately in
Actions for changes to the repair worker, validators, and their workflows.
The release has two Linux amd64 binaries,
`SHA256SUMS`, and `release.json` containing the source revision, worker hash,
and immutable image references. Workflow jobs verify the worker binary
against the version and hash in `.github/worker-release.json`. Updating the
lock advances the installed worker. Set `SNAPFORGE_REPAIR_AGENT_DIGEST` to the
verified agent image digest from the same release manifest to enable
classification and repair routing.

Publish the compatible binary from successful push CI before switching a
workflow invocation to a new worker phase. Verify the release checksum and
advance the worker lock with the workflow cutover.

## Records and health

- [Data branch and publication](data-branch.md) covers envelope authorization,
  record layout, bootstrap, retention and publisher identity.
- [Safety model](safety-model.md) covers credentials, browser authorization
  and target effects.
- [Local dashboard](dashboard.md) covers snapshot polling and cached health.
- [Remediators and validators](remediators.md) covers the repair lifecycle and
  validation.
