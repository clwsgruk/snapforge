# Troubleshoot Snapforge

## Recover an interrupted run

[Trace the operation](action-history.md) before retrying. If a target write may
have succeeded, check the exact run, workflow, comment, fork commit or PR first.
For operator-owned work use [dashboard resume controls](dashboard.md#retry-dismiss-or-resume)
when available. New Decision results require the operator App as triggering actor.

| What you find | Next step |
| --- | --- |
| A matching accepted receipt | Use its outcome. Publication already committed. |
| Trusted upload, failed publication | Rerun the publisher job with the [original handoff](data-branch.md#trusted-result-handoff). |
| Accepted validation, missing stage | [Recover staging](remediators.md#recovery-and-support-operations) from the committed candidate. |
| No usable upload | Check **Maintenance → recover**. It runs every 15 minutes and on demand. |
| Run older than the signed data root | Review the live target and start a fresh monitor. |

[Recovery](../internal/ledger/claim_jobs.go) checks a bounded set of claims.
Active runs, unverifiable owners and multiple matching jobs remain pending.
A finished attempt with a missing job or unconfirmed effect can receive a provisional
outcome. Later authenticated worker evidence takes precedence.

## Dashboard health

Check [health and timestamps](dashboard.md#time-and-health-semantics). For an overdue
scan, open the [monitor report](actions-pipeline.md#follow-a-monitor-run) and inspect
repository coverage and the scan job’s REST request count. A recent publication or
browser poll can coexist with old observations.

For disabled controls, check the revision, cache freshness, publisher trust and
[operator authorization](safety-model.md#dashboard-authorization). For
`skipped-no-write-credential`, check the [selected token](target-credentials.md).

## Growth

**Analytics → Data-branch growth → Measurement details** shows tree and history
size, file and commit counts, seven-day growth and snapshot fetch time.
**Maintenance → measure** runs Mondays at 06:23 UTC and on demand.
Review archiving above 5 MiB for the snapshot or rotation above 250 MiB for
reachable history. [Thresholds](../internal/operation/measure_thresholds.go) only flag review.
