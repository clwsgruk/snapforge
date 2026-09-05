# DBOS maintenance pipeline

This describes the implementation at source revision `33686a5` (2026-09-05),
not a claim about which revision is deployed. See [classifiers](classifiers.md),
[remediators](remediators.md), and the [safety model](safety-model.md).

## End-to-end flow

```mermaid
flowchart TD
    Timer["Hourly DBOS schedule"] --> Discover["Discover Tokenator repositories"]
    Manual["Authenticated UI or CLI discovery request"] --> Discover
    Discover --> Scan["Enqueue repository scans"]
    Direct["Explicit repository scan"] --> Scan
    Scan --> Observe["Collect GitHub facts and immutable observation"]
    Observe --> Publish["Upsert findings; resolve missing findings only after a clean scan"]
    Publish --> Kind{"Finding kind"}
    Kind -->|"Testing issue or open PR"| Notify["Participation-aware FYI workflow"]
    Kind -->|"Failed workflow"| Rules["Ordered deterministic classifiers"]
    Rules --> Strong{"Authoritative result at confidence >= 0.80?"}
    Strong -->|No| Agent["Optional classification agent"]
    Strong -->|Yes| Record["Persist classification"]
    Agent --> Record
    Record --> Review{"Human review required?"}
    Review -->|Yes| Wait["Persist action; wait for bound decision"]
    Wait -->|Dismiss| Stop["Stop without rerun or patch"]
    Wait -->|Confirm disposition| Route{"Disposition"}
    Review -->|No| Route
    Route -->|Transient| Rerun["Revalidate exact GitHub attempt; rerun failed jobs"]
    Route -->|Blocked| Blocked["Acknowledgement-only action; no rerun or patch"]
    Route -->|Non-transient| Remediate["Agent remediation and validation"]
    Remediate --> Stage["Push proposed commit to operator fork"]
    Stage --> Approval["Wait for PR approval"]
    Approval -->|Approve| Submit["Revalidate base and staged commits; open PR"]
    Approval -->|Reject| Stop
    Approval -->|Request revision| Remediate
```

An unknown or low-confidence classification requires human review. An
authoritative transient result also requires review after its one automatic
rerun allowance has been used. It remains transient: retry exhaustion is not
evidence of a repository defect. A recognized Snapcraft `ServerError()` bypasses
both agents and follows the recovery branch, subject to that allowance.

The diagram is logical flow, not one long serial job. Discovery enqueues scans
without waiting for their completion; scans similarly enqueue finding workflows.
A finding waits for its rerun/FYI child, but returns `remediation-started` after
launching remediation. The remediation parent waits for its agent and validation
children, then can remain waiting for an operator long after those children finish.

## Workflow and queue inventory

The registrations are in [maintenance/service.go](../internal/features/maintenance/service.go).
Queue settings below are the settings supplied by this application; DBOS applies
concurrency limits per partition when partitioned queues are enabled.

| Registered workflow | Queue / partition | Responsibility |
| --- | --- | --- |
| `maintenance.scheduled-discovery` | DBOS schedule | Artifact expiry collection, inventory discovery and scan fan-out. |
| `maintenance.discovery` | `repository-discovery`; configured global concurrency 1 | Manually enqueued inventory discovery and fan-out. |
| `maintenance.repository-scan` | `repository-maintenance`; repository partition | Collect and persist one repository observation; publish finding children. No explicit concurrency limit is set on this queue. |
| `maintenance.finding` | No named queue | Classify one failure or route an issue/PR to FYI; wait for classification review if needed. |
| `maintenance.rerun` | `github-mutations`; repository partition; configured concurrency 1 | Guarded GitHub rerun and audit recording. |
| `maintenance.notify` | `github-mutations`; repository partition; configured concurrency 1 | Check existing participation and cooldown before an FYI comment. |
| `maintenance.remediate` | No named queue | Coordinate base resolution, agent, validation, staging and approval. |
| `maintenance.agent-remediation` | `agent-remediation`; global concurrency 1 | Select a remediator and invoke the isolated runner. |
| `maintenance.snap-validation` | `snap-validation`; global concurrency 1 | Run the required validator registry on the dedicated runner. |

The classification agent runs inside the `classify-finding` step; it is **not**
an `agent-remediation` queue item. Do not infer a classification-agent concurrency
limit from the remediation queue's limit.

## Collection and identity

[Collection](../internal/features/collection/repository.go) starts with the
Tokenator inventory, skips archived/disabled repositories, and collects current
workflows, open testing issues, open PRs and recent workflow runs. Recognized
workflow roles receive additional per-workflow run queries. This is a live-state
monitor, not a complete historical failure archive.

[Run selection](../internal/features/collection/runs.go) retains the latest
completed failing run per workflow kind, filters removed workflows and closed-PR
runs when the relevant scans succeed, and suppresses an older cancelled run when
a newer run is active. `failure`, `timed_out` and `cancelled` are treated as failing
conclusions here; automatic recovery itself requires a current `failure`.

Failed-job logs and annotations come from the exact observed attempt; successful
matrix jobs are excluded. Each log has a bounded excerpt and job identity. Finding
and approval links use immutable input/observation coordinates rather than the
mutable latest GitHub run URL.

| Identity | Binding / implication |
| --- | --- |
| Observation | New durable document per collection, referenced as `db://documents/...`. |
| Failed finding | Hash of repository, workflow kind and head SHA; later observations can update the finding record. |
| Failure workflow | Finding ID + attempt number + write/observe mode + `triage-v6`. |
| Classification | Hash of finding ID, observation reference and classifier ID. |
| Rerun / remediation child | Finding ID + classification ID. |
| Agent / validation child | Remediation execution ID + remediation iteration number. |
| Proposal | Finding, iteration and patch/validation/staged-commit hashes; approval binds base, patch, validation and staged commit. |

Stable DBOS IDs can return an existing execution rather than creating a new one.
Follow its persisted parent and immutable input: a newer caller referencing an old
child does not mean that the child executed twice or has two parents. GitHub attempt
numbers, remediation iterations and DBOS recovery attempts are different counters.

## Persistence, recovery and decisions

```mermaid
sequenceDiagram
    participant UI as Authenticated dashboard
    participant Store as Application SQLite records
    participant Relay as Decision outbox delivery
    participant DBOS as DBOS workflow journal
    participant WF as Waiting workflow
    UI->>Store: Validate actor, nonce, binding and single-use decision
    Store->>Store: Commit decision and outbox entry transactionally
    Relay->>Store: Read pending decisions
    Relay->>DBOS: Send decision to execution topic
    Relay->>Store: Mark delivered
    DBOS->>WF: Complete durable receive
    WF->>WF: Check action identity and disposition
    WF->>Store: Record outcome / next proposal
```

The application tables and DBOS journal share the configured `monitor.db` SQLite
database. Artifact bytes live in the state-volume artifact store, not in workflow
outputs. DBOS records step results and recovers interrupted workflows at launch;
ordinary shutdown is deliberately not propagated as durable workflow cancellation.
Explicit cancellation and retry/fork are separate operator operations.

Step retries have operation-specific limits: discovery and collection use three,
classification two, rerun two, and agent invocation one. These are DBOS step retry
settings, **not** permission for extra GitHub reruns. External side effects still
need guards: GitHub's current attempt/head/conclusion are reread, existing PRs are
looked up, and proposal commit bindings are checked before submission. A workflow
journal alone does not make arbitrary HTTP writes exactly-once.

Decision delivery runs at server startup and following dashboard decision handling;
the current implementation does not have an independent periodic outbox delivery
worker. Workflow receives wait up to 365 days; action items normally expire after
30 days. Those are distinct deadlines, not a documented timeout/escalation policy.

## Boundaries and omissions

- **Historical coverage:** collection is bounded and latest-state-oriented. It
  does not scan every organisational workflow failure from the last 90 days;
  [the audit](classifiers.md#90-day-organisational-failure-audit) is a separate,
  read-only analysis.
- **Pagination:** production collection has single-page requests for workflows,
  issues, PRs, attempt jobs and annotations. A failure beyond those limits can be
  missed. The audit explicitly paginates its inventory and job requests.
- **Cancelled-job evidence:** a failed workflow can contain only cancelled jobs
  with platform-error annotations. Collection currently drops those annotations;
  the audit found hosted-runner allocation and internal Actions errors this way.
- **Concurrency:** `repository-concurrency` is passed into collection options but
  is not wired into the DBOS repository queue's concurrency setting. Finding and
  classification-agent work also has no dedicated bounded queue.
- **Write gating:** reruns refuse writes when disabled; remediation admission
  returns `remediation-disabled`; FYI returns without writing. The classification
  agent is not disabled by the GitHub-write gate. A transient finding in observe
  mode can therefore produce a failed rerun child rather than a clean “would rerun”
  result. These distinctions matter when interpreting the dashboard.
- **Existing approvals:** changing classifier policy does not invalidate an
  already-staged proposal. Operator review is still required; deploying a rule
  fix does not retrospectively prove an old patch correct.
- **Human classification:** the review accepts transient or non-transient, not
  blocked. It preserves the original confidence; a low-confidence result confirmed
  non-transient can still fail the remediator's `>= 0.80` eligibility check.

## Source map

- [Workflow orchestration](../internal/features/maintenance/workflows.go)
- [Remediation orchestration](../internal/features/maintenance/remediation_workflow.go)
- [Process wiring and runner selection](../cmd/snapcrafters-monitor/server_commands.go)
- [DBOS adapter and retry/fork](../internal/execution/engine.go)
- [Dashboard decision persistence](../internal/state/harness.go)
- [Decision delivery](../internal/features/maintenance/service.go)
