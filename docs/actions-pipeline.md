# GitHub Actions pipeline

The trusted workflow ref is `main`. Each scheduled or requested scan has one
monitor run. The publisher App commits redacted outcomes to `refs/heads/data`.
The dashboard loads the verified projection from that branch.

## Follow a monitor run

```mermaid
flowchart LR
    Scan["Scan pinned inventory"] -->|Coverage and assessments| Publish["Publish scan and reserve classification"]
    Publish -->|Inconclusive cases| Classify["Classify and publish each verdict"]
    Publish -->|Deterministic routes| Plan["Reserve eligible work"]
    Classify -->|Accepted or missing verdicts| Plan
    Plan -->|Repair IDs| Repair["Validate, publish and stage each repair"]
    Plan -->|Effect IDs| Effect["Execute and publish each quick effect"]
    Repair --> Report["Report the run"]
    Effect --> Report
    Report --> Finish["Publish remaining operator decisions"]
```

Open the monitor run and read its final job summary. It lists coverage by
repository, classifications, outstanding owners, and durable outcomes. Follow
the job link for execution details or the fork compare link to review the exact
staged change. The report records skipped jobs, partial coverage and missing
publications alongside successful work. A published worker error appears beside the affected operation. The report succeeds when it can verify and write the required records.

The monitor runs at minute 17 of every even UTC hour on a best-effort schedule. The first
attempt fetches Tokenator once and persists the inventory before collection.
A rerun restores that inventory. If the original pin is unavailable, start a
new monitor run for a fresh inventory. A repository needs a current, complete
observation to authorize new work or resolve a finding that has disappeared.

The publisher reserves work against the current data head. One run can claim
up to five agent classifications, five repairs and ten quick effects.
Deferred eligible work can be reconsidered by a later scan. Each remediation
job publishes independently, so its result can reach the dashboard while
sibling jobs are still running. The final publisher job releases new operator
controls after the report. Maintenance can publish a missed completion after
verifying the latest attempt has ended.

## Workflow roles

| Workflow | Entry point and responsibility |
| --- | --- |
| [`monitor.yaml`](../.github/workflows/monitor.yaml) | Scheduled, dashboard or manual scan. Collect coverage, classify, reserve work and report. |
| [`repair.yml`](../.github/workflows/repair.yml) | Reusable classifier or repair jobs. Publish verdicts and repair evidence, then stage validated repairs. |
| [`decision.yml`](../.github/workflows/decision.yml) | Accept authenticated operator decisions or execute a monitor's committed automatic effect. |
| [`publish-state.yml`](../.github/workflows/publish-state.yml) | Verify and publish exact worker results, reserve monitor work, or perform protected maintenance. |
| [`maintenance.yml`](../.github/workflows/maintenance.yml) | Reconcile every 15 minutes and measure the data branch Mondays at 06:23 UTC. Recovery and measurement are also available on demand. |
| [`ci.yml`](../.github/workflows/ci.yml) | Check source, agent and dashboard images, and publish the tested dashboard image from `main`. |

## Decisions and recovery

A dashboard request starts a separate operator decision run. The publisher
evaluates the request against the current binding and commits any authorized
child in the same transaction. The child runs inside that decision run.
Approval enables the guarded PR operation for the recorded staging commit.
Rerun, enable and FYI are the monitor's automatic effects. See
[remediators and validators](remediators.md) for repair and staging behavior.

Maintenance checks the latest Actions attempt and job for unfinished claims.
Active or queued work remains with its owner. A missing result can produce a
provisional outcome, which later authenticated worker evidence can supersede.
See [data branch and publication](data-branch.md) for receipt verification,
retry semantics and bootstrap.

## Worker revisions

A push to `main` makes the new source available to operational workflows
immediately. Each run builds `snapforge` from its event commit. Classifier and
repair jobs compile `cmd/snapforge-agent` from the same checkout and package it
with OpenCode. Setup verifies that the image's `snapforge-agent version` matches
the controller commit, then the worker launches that image by its local ID.
A rerun uses its original source revision. Start a fresh run to
use a fix that's just reached `main`.

Compare the run's commit with `snapforge version` in worker setup and with
`application_version` in the snapshot that the run published. For a bad source
change, revert it on `main`, reconcile any outstanding claims and start a new
run. Dashboard image publication and operator-host deployment have separate
checks. See [dashboard startup](dashboard.md#configuration-and-startup).
