# DBOS maintenance pipeline

The harness collects immutable observations, classifies failed jobs, and routes
them to guarded recovery, human review or validated repair. See
[classifiers](classifiers.md), [remediators](remediators.md) and [safety](safety-model.md)
for each stage's decision rules.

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

Discovery enqueues scans without waiting; scans enqueue finding workflows the same
way. A finding waits for rerun/FYI children but returns `remediation-started` after
launching remediation. The remediation parent waits for agent and validation
children, then for the operator. Only clean scans resolve absent findings.

## Workflow and queue inventory

Names below have the `maintenance.` prefix. The
[service](../internal/features/maintenance/service.go) registers all nine workflows.
DBOS applies partitioned-queue concurrency limits per partition.

| Workflow | Queue / partition | Responsibility |
| --- | --- | --- |
| `scheduled-discovery` | DBOS schedule | Artifact expiry, inventory and scan fan-out |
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
repositories and reads workflows, open testing issues, PRs and recent runs.
[Run selection](../internal/features/collection/runs.go) retains the latest completed
failure per workflow kind, filters removed workflows/closed PRs when scans succeed,
and suppresses an older cancelled run while a newer run is active. Failing
conclusions include `failure`, `timed_out` and `cancelled`; automatic reruns require
`failure`.

Workflow/issue/PR collection is single-page. Attempt jobs are paginated to a
10,000-job safety limit; failed pages mark evidence incomplete. Log/annotation
bounds and job-consensus rules are defined in [classifiers](classifiers.md#evidence-and-limits).
This is a live-state monitor, not a historical failure archive.

| Record | Identity / binding |
| --- | --- |
| Observation | Immutable document per collection: `db://documents/...` |
| Failed finding | Hash of repository, workflow kind and head SHA |
| Failure workflow | Finding + attempt + write/observe mode + `triage-v7` |
| Classification | Hash of finding, observation reference and classifier ID |
| Classification evidence | Job results and matched signals, stored as a document and step result |
| Classification-agent output | Finding + observation + job ID + base SHA |
| Rerun / remediation child | Finding + classification ID |
| Agent / validation child | Remediation execution + iteration |
| Proposal | Finding, iteration, patch/validation/staged-commit hashes; approval also binds base SHA |

Reusing a DBOS ID returns the existing execution and its original parent/input.
GitHub attempts, remediation iterations and DBOS recovery attempts are separate
counters. Failure links use the observed GitHub attempt, not the latest run URL.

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

Application tables and DBOS share `monitor.db`; large artifacts live outside the
journal. DBOS persists step results and recovers interrupted workflows at launch.
Ordinary shutdown does not durably cancel work.

Runtime version is `maintenance-v2`. Execution, recovery and retry/fork are
version-pinned: incompatible journals remain visible but cannot resume on this
runtime. Drain or explicitly cancel incompatible work before changing runtime
versions; use fresh collection for current evidence. Approving a version-pinned
action does not migrate it. There is no automatic migration, cancellation or wipe.
Client-only discovery is versionless and runs on the latest runtime.

Step retry settings: discovery/collection 3, classification/rerun 2, agent invocation
1. These do not grant additional GitHub reruns or exactly-once external writes;
the [safety guards](safety-model.md) still apply.

Decision delivery runs at startup and after dashboard decisions, without an
independent periodic relay. Receives wait up to 365 days; action items normally
expire after 30 days. There is no automatic timeout escalation. Classification
changes do not invalidate staged proposals.

Source: [orchestration](../internal/features/maintenance/workflows.go),
[classification](../internal/features/maintenance/classification.go),
[Pages checks](../internal/features/maintenance/pages_recovery.go),
[DBOS adapter](../internal/execution/engine.go).
