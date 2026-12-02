# Operational visibility

## Monitor and publishing runs

Open the monitor run summary for repository coverage, classification routes,
claimed work, typed outcomes and links to the dashboard or staged GitHub
compare. The scan job reports its authenticated REST request count. Read
missing or incomplete coverage before interpreting a finding's absence.
[Action history](action-history.md) explains how to trace one operation.

## Recover an interrupted run

1. Find the operation and its owning run in the dashboard. Check the run
   attempt, job outcome and accepted receipt before repeating an action.
2. If a trusted result upload exists and the publisher failed, rerun the
   publisher job with its retained handoff. The receipt confirms whether the
   update already committed.
3. If no trusted result is available, check **Maintenance → recover**.
   Recovery runs every 15 minutes and can also be dispatched manually.
   It checks a bounded set of outstanding claims against verified run and job
   attempts. Active work stays pending. An abandoned or ambiguous job can
   get a provisional outcome. A subsequently accepted worker result takes
   precedence.
4. If a target write may already have happened, inspect the typed outcome and
   look for the exact effect before retrying. An older retained-artifact
   backlog uses the separate manual **replay** task. Its cursor and backlog
   report expose pagination and retention gaps.

## Dashboard health

`GET /api/v1/health` reports observation time, snapshot generation time,
publisher trust, cache staleness and scan overdue state. An
`initial-fetch-failed` result means the cache has yet to load a snapshot.
A stale cache still serves its previous snapshot.

The browser polls `/api/v1/dashboard` every minute. Monitor collection is
scheduled at minute 17 UTC each hour on a best-effort basis. The dashboard
marks the scan overdue after two hours without a completed collection.
Observation time belongs to collection and generation time belongs to the
publisher. Repair duration does not change either.

## Growth

**Maintenance → measure** runs weekly on Monday at 06:23 UTC and on demand.
It records pinned dashboard and tree bytes, reachable history bytes, file and
commit counts, seven-day growth and raw snapshot fetch time. The dashboard
flags review when the snapshot exceeds 5 MiB or reachable history exceeds
250 MiB. The flags trigger review of archiving or rotation.
