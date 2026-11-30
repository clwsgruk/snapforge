# Operational metrics

Snapforge serves Prometheus metrics at `/metrics`. Durable maintenance runs
independent repository workflows; it does not define a global monitor cycle.
Metrics use bounded labels and do not expose repository, execution, finding or
error-message labels.

## Process activity

| Metric | Labels | Meaning |
| --- | --- | --- |
| `snapforge_maintenance_operations_total` | `phase`, `result` | Local operation attempts that returned, including retries. |
| `snapforge_maintenance_operation_duration_seconds` | `phase`, `result` | Duration of those attempts in seconds. |
| `snapforge_maintenance_operations_in_flight` | `phase` | Additive active local calls, not durable queue depth. |

Phases are `discovery`, `collection` and `publication`. Results are `success`,
`error` and `canceled`; cancellation includes deadline errors. Persisting a
partial observation is a successful collection operation. Failed attempts and
successful retries count separately. Journal replay skips the step closure and
contributes no local attempt. Process restart resets counters and active calls.
Manual scans follow the same semantics even when the scheduler is disabled.
Long-lived approval waits, classifier history and expired artifact cleanup are
outside these three phases.

## Durable observation coverage

Every scrape reads current inventory and relevant observation cache entries in
one consistent read transaction. Population counts are exact and uncapped;
duplicate inventory names count once. Removed repositories and their old cache
payloads are excluded. Archived empty observations count as observed.

| Metric | Meaning |
| --- | --- |
| `snapforge_observation_sample_success` | 1 for a successful completed sample, 0 for read, projection or deadline failure. |
| `snapforge_observation_inventory_available` | 1 for existing inventory, 0 for missing inventory; emitted only on successful samples. |
| `snapforge_observation_repositories{state}` | Unique `monitored`, `observed`, `missing` and `partial` populations. |
| `snapforge_observation_inventory_collected_unixtime` | Inventory observation time, absent when inventory is missing. |
| `snapforge_observation_oldest_collected_unixtime` | Oldest observation time among observed monitored repositories, absent if none. |
| `snapforge_observation_newest_collected_unixtime` | Newest such observation time, absent if none; does not imply full coverage. |
| `snapforge_observation_sample_unixtime` | Successful sample completion time, distinct from observation time. |

`monitored = observed + missing`. `partial` is a subset of `observed`, identified
by nonempty collector errors. These four states are overlapping categories, not
four populations to add together. Optional historical absent/null collector
errors mean no recorded errors. Missing observation cache entries count as
missing. Selected corrupt JSON, invalid types/timestamps, dangling references
or wrong document kinds fail the whole sample rather than implying health.

Missing inventory is a successful sample with availability 0, zero counts and
no inventory/observation timestamps. Existing empty inventory has availability
1, zero counts, its valid inventory timestamp and no observation timestamps.
On failure only sample success 0 is emitted: availability, counts and times are
omitted, and previous good values are not served as a fresh sample.

Each collector serializes scrapes with a two-second cooperative context budget
covering waiting for ownership and source work. Expired results are rejected,
including a source that returns success late. This is not a hard latency bound:
SQLite connection initialization or busy handling can delay return beyond the
deadline. Work remains synchronous; no abandoned background query is launched.
Independent registries have independent collectors. Samples survive process
restart through durable inventory/cache state; the scrape completion time does
not survive or change the stored observation timestamps.

## Data-branch dashboard health

The new `snapforge-dashboard` process does not expose the legacy DBOS maintenance
metrics. `GET /api/v1/health` reports cached projection health, observation and
generation times, stale cache state, publisher trust and scan-overdue state
without making a GitHub request. Its
`initial-fetch-failed` response means no snapshot has ever loaded; `stale: true`
means a validated cached snapshot remains available after a refresh failure.
These states have different operator meanings and must not share an alert.

The browser polls the dashboard API every minute. This is not the monitor
schedule. Collection is hourly at :17 UTC on a best-effort GitHub Actions schedule,
with an overdue flag after two hours without a completed scan. There is no
next-collection countdown to alert on. Observation time, publisher generation
time and browser refresh time remain separate.

Each poll resolves the data ref once; raw `dashboard.json` fetches occur only for
a changed SHA. Repeated raw fetches of an unchanged SHA indicate a cache or schema
failure, not normal polling.

## HTTP and GitHub requests

HTTP request counters and durations use route and method labels, with response
status on counters. The HTTP in-flight gauge counts active local requests.
GitHub operation counters use method and success/error result labels; durations
use method labels.

The unused caller-owned cycle recorder and its metric families have been
removed: `snapforge_cycles_total`, `snapforge_cycle_duration_seconds`,
`snapforge_cycle_running`, `snapforge_last_success_unixtime`,
`snapforge_snapshot_collected_unixtime` and `snapforge_snapshot_items`.
Dashboards and alerts referencing those names should use maintenance activity
and durable observation coverage instead. The removed recorder was not wired
into durable maintenance, so those signals did not represent current work.
