# DBOS maintenance pipeline

The harness routes immutable observations through [classification](classifiers.md),
[recovery or repair](remediators.md), and [approval gates](safety-model.md).

## End-to-end flow

```mermaid
flowchart TD
    Trigger["Hourly schedule / UI / CLI"] --> Discover["Discover Tokenator repositories"]
    Discover --> Scan["Repository scans"]
    Direct["Explicit repository scan"] --> Scan
    Scan --> Observe["Store observation and findings"]
    Observe -->|"Issue / PR"| Notify["Participation-aware FYI"]
    Observe -->|"Failed workflow"| Classify["Classify per job; aggregate evidence"]
    Classify --> Review{"Human review required?"}
    Review -->|Yes| Decision["Wait for bound decision"]
    Decision -->|Dismiss| Stop["Stop"]
    Decision -->|Confirm| Route{"Disposition"}
    Review -->|No| Route
    Route -->|Transient| Recover["Guarded rerun / Pages state checks"]
    Route -->|Blocked| Notice["Acknowledgement-only notice"]
    Route -->|Non-transient| Preflight["Check validators and runner tools"]
    Preflight -->|Unavailable| Notice
    Preflight -->|Ready| Repair["Agent repair and validation"]
    Repair -->|Valid patch| Stage["Push fork branch; persist proposal"]
    Stage --> Approval["Wait for PR approval"]
    Approval -->|Approve| Submit["Revalidate commits; open PR"]
    Approval -->|Reject| Stop
    Approval -->|Revise| Repair
```

Discovery → scan → finding is asynchronous fan-out. Findings wait for rerun/FYI
children, but return `remediation-started` when launching repairs. Remediation waits
for agent, validation and operator decisions. Only clean scans resolve absent findings.

## Workflow and queue inventory

The [service](../internal/features/maintenance/service.go) registers these ten
`maintenance.*` workflows. Partitioned concurrency limits apply per partition.

| Workflow | Queue / partition | Responsibility |
| --- | --- | --- |
| `scheduled-discovery` | DBOS schedule | Artifact expiry, inventory and scan fan-out |
| `snapcraft-cleanup` | DBOS schedule, every three hours | Remove stopped Snapcraft LXD build instances older than three hours; validation also runs `snapcraft clean --use-lxd` on completion |
| `discovery` | `repository-discovery`; concurrency 1 | Manual inventory and fan-out |
| `repository-scan` | `repository-maintenance`; repository partition | Collect observation; publish findings |
| `finding` | No named queue | Classify, review, route; durable Pages checks |
| `rerun` | `github-mutations`; repository partition, concurrency 1 | Guarded rerun and audit |
| `notify` | `github-mutations`; repository partition, concurrency 1 | Participation-aware FYI |
| `remediate` | No named queue | Base, agent, validation, staging and approval |
| `agent-remediation` | `agent-remediation`; concurrency 1 | Invoke isolated remediator |
| `snap-validation` | `snap-validation`; concurrency 1 | Run validators |

The classification agent runs inside `classify-finding`, outside the remediation
queue. Finding/classification work has no dedicated concurrency bound.
`repository-concurrency` is not wired to the DBOS repository queue.

## Collection and identity

[Collection](../internal/features/collection/repository.go) skips archived/disabled
repositories. [Run selection](../internal/features/collection/runs.go) retains the
latest completed failure per workflow kind, excludes removed workflows/closed PRs
on successful scans, and suppresses older cancellations while a newer run is active.
Failure conclusions: `failure`, `timed_out`, `cancelled`; automatic reruns require
`failure` except when a trusted check-run annotation proves a cancelled job hit
GitHub's maximum execution time.

Workflow/issue/PR reads are single-page; attempt jobs are paginated to 10,000 jobs.
Failed pages mark evidence incomplete. See [evidence limits](classifiers.md#evidence-and-limits).
Collection observes live state, not a historical archive.

| Record | Identity / binding |
| --- | --- |
| Observation | Immutable document per collection: `db://documents/...` |
| Failed finding | Hash of repository, workflow kind and head SHA |
| Failure workflow | Finding + attempt + write/observe mode + `triage-v15` |
| Classification | Hash of finding, observation reference, policy revision and classifier ID |
| Classification evidence | Policy revision, job provenance, matches and exclusions, stored as a document and step result |
| Classification-agent output | Policy revision + finding + observation + job ID + base SHA |
| Rerun / remediation child | Finding + classification ID |
| Operator remediation retry | Hash of terminal predecessor ID; predecessor recorded in `retry_of` |
| Agent / validation child | Remediation execution + iteration |
| Proposal | Finding, iteration, patch/validation/staged-commit hashes; approval also binds base SHA |

DBOS ID reuse returns the original execution, parent and input. GitHub attempts,
remediation iterations and DBOS recoveries are separate counters. Failure links
identify the observed GitHub attempt.

## Persistence, recovery and decisions

```mermaid
sequenceDiagram
    participant UI as Dashboard
    participant Store as Application SQLite
    participant Relay as Decision relay
    participant DBOS as Workflow journal
    UI->>Store: Validate actor, nonce and binding
    Store->>Store: Commit decision and outbox entry
    Relay->>Store: Read pending decisions
    Relay->>DBOS: Send decision to execution
    Relay->>Store: Mark delivered
    DBOS->>DBOS: Resume workflow and verify action and disposition
```

Application tables and DBOS share `monitor.db`; artifacts live outside the journal.
DBOS recovers interrupted workflows at launch. Shutdown does not cancel work.

Runtime version: `maintenance-v3`. Execution, recovery and retry/fork are
version-pinned. Incompatible executions remain visible but cannot resume, including
through approval; they require draining or explicit cancellation. No automatic
migration, cancellation or wipe occurs. Client-only discovery uses the latest runtime.

Step retries: discovery/collection 3, classification/rerun 2, agent invocation 1.
These grant neither extra GitHub reruns nor exactly-once external writes.

Decisions are delivered at startup, on dashboard submission and when resolving a
finding invalidates its pending triage review. Receives wait up to 365 days; actions
normally expire after 30 days, without timeout escalation. Classification changes do
not invalidate staged proposals.

Source: [orchestration](../internal/features/maintenance/workflows.go),
[classification](../internal/features/maintenance/classification.go),
[Pages checks](../internal/features/maintenance/pages_recovery.go),
[DBOS adapter](../internal/execution/engine.go).
