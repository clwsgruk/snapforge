# Operational visibility

## Monitor and publishing runs

`monitor.yml` lists discovery, repository batches and reconciliation as separate
jobs. Each discovery or scan worker reports its authenticated GitHub REST request
count in the job log. Compare expected and returned batches in the scan record,
then inspect repository coverage to distinguish partial results from missing
repositories.

`publish-state.yml` records Git Data commits, durable event receipts and the
publication cursor. Check `publication_backlog` in the dashboard projection for
an overdue publication or a retention gap. `sweep.yml` reconciles operations with
missing worker outcomes against their recorded Actions attempts.

## Dashboard health

`GET /api/v1/health` reports cached projection health, observation and generation
times, stale cache state, publisher trust and scan-overdue state. It uses the
dashboard cache to answer. An `initial-fetch-failed` response indicates that no
snapshot has loaded. `stale: true` means a validated snapshot remains available
after a refresh failure.

The browser polls the dashboard API every minute. Collection runs hourly at
minute 17 UTC, best effort. The dashboard flags an overdue scan after two hours
without a completed collection. Observation time, publisher generation time and
browser refresh time are independent.

Each poll resolves the data ref once and fetches raw `dashboard.json` only for a
changed SHA. Repeated raw fetches for an unchanged SHA can indicate a cache or
schema failure.

## Growth

`measure.yml` times a pinned snapshot fetch and records monthly statistics about
tree size, packed reachable history, file and commit counts, and seven-day
growth. The dashboard shows the latest measurement. Snapshots larger than 5 MiB
and reachable history larger than 250 MiB raise separate review flags.

See [the workflow guide](actions-pipeline.md) and [data-branch protocol](data-branch.md).
