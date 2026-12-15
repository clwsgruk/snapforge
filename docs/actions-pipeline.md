# GitHub Actions pipeline

## Follow a monitor run

Open **Monitor → Report this monitor run**. Check repository coverage first,
then the finding, its classification and the owning job. A successful report
can include skipped jobs, missing publications or worker errors. Use **Verified
data revision** to [trace an outcome](action-history.md).

```mermaid
flowchart TD
    Scan[Pin inventory and scan] --> Publish[Publish coverage and assessments]
    Publish -->|Inconclusive| Classify[Classify and publish verdicts]
    Publish -->|Deterministic| Plan[Reserve eligible work]
    Classify --> Plan
    Plan --> Repair[Repair, validate and stage]
    Plan --> Apply[Rerun, enable or notify]
    Repair --> Report[Report outcomes]
    Apply --> Report
    Report --> Finish[Release eligible operator controls]
```

Monitor runs at minute 17 of even UTC hours, best effort. Start it manually in
Actions or use **Run monitor** on the [dashboard](dashboard.md#check-scan-coverage-and-ownership).
Reruns reuse the pinned Tokenator inventory. Start a new run to refresh it.

Each run can reserve five agent classifications, five repairs and ten automatic
effects. Jobs publish independently. New operator controls wait for the [monitors holding them](../internal/ledger/monitor_reviews.go) to finish.
Check [claims and deferrals](data-branch.md#scan-coverage-and-claims) for missing work.

## Workflow roles

| Workflow | Responsibility and worker commands |
| --- | --- |
| [monitor.yaml](../.github/workflows/monitor.yaml) | Collect and report with `scan pin`, `scan observe`, `state report-monitor`. |
| [repair.yml](../.github/workflows/repair.yml) | Run `classify claimed` or the [repair sequence](remediators.md) of `repair admit`, `repair run`, `repair normalize` and `repair stage`. |
| [decision.yml](../.github/workflows/decision.yml) | Evaluate operator requests with `action evaluate`. Apply approved or automatic effects with `action credential-scope` and `action execute`. |
| [publish-state.yml](../.github/workflows/publish-state.yml) | Serialize [publication](data-branch.md) with `state publish-result`, `state plan-monitor`, `state finish-monitor`, `state recover` and `state bootstrap`. |
| [maintenance.yml](../.github/workflows/maintenance.yml) | [Recover](observability.md) every 15 minutes and run `state measure` Mondays at 06:23 UTC. Both run on demand. |
| [classifier-replay.yml](../.github/workflows/classifier-replay.yml) | [Replay archived jobs](classifier-analytics.md#replay-historical-classifier-inputs) on demand. |
| [ci.yml](../.github/workflows/ci.yml) | Check source and images. Publish the tested dashboard for the current `main` head. |

Repair and classifier replay use `agent credential` and `agent cleanup` for
the provider key. The [validation guest](../internal/validation/lxd.go) runs `repair validate`.
Set `SNAPFORGE_DASHBOARD_URL` for report links and `SNAPFORGE_PUBLISHER_CLIENT_ID`
for the [publisher App](safety-model.md) in Actions variables.

## Dashboard image publication

On a push to `main`, **Dashboard image** builds and smoke-tests the image
while the source, race and visual checks run. **Publish dashboard latest**
waits for those checks and the image job, verifies the archive checksum and
image revision, then rechecks the head of `main` before pushing `latest`.
Superseded revisions skip the push. If the seven-day artifact has expired,
rerun all jobs to rebuild the image.

## Decisions and recovery

A dashboard decision starts its own run. The publisher verifies the request,
commits the decision and reserves any child together. That run executes the child.
[Maintenance](observability.md#recover-an-interrupted-run) reconciles unfinished claims
and can release controls after the owning monitor ends.

## Worker revisions

Each operational run builds `snapforge` from its triggering `main` commit.
[Agent setup](../.github/actions/build-agent/action.yml) packages OpenCode and
`snapforge-agent` in a local image, checks the agent version and passes the image ID.
Compare the run SHA with `snapforge version` and the `application_version` of
the checkpoint it published.

A rerun keeps its original source. To pick up a fix or revert, reconcile outstanding
claims and start a fresh run. Verify [dashboard deployment](dashboard.md#configuration-and-startup)
separately.
