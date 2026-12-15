# Architecture

GitHub Actions schedules work. The Go worker collects observations, applies policy
and executes reserved operations. Only the publisher updates the public `data` branch.

```mermaid
flowchart LR
    Monitor[Monitor] -->|Scan results| Publisher
    Publisher -->|Signed records and snapshot| Data[(data branch)]
    Data -->|Verified claims| Workers[Classify, repair or apply]
    Workers -->|Results| Publisher
    Workers -->|Guarded writes| GitHub[Target repositories]
    Data -->|Verified snapshot| Dashboard
    Dashboard -->|Scan request| Monitor
    Dashboard -->|Operator decision| Decision
    Decision -->|Evaluated intent| Publisher
```

A **finding** identifies a problem across scans. A **claim** reserves work for a run.
An **operation** tracks one unit of work and its owning Actions run. An **event** reports a transition.
A [receipt](data-branch.md#records) identifies the published result or confirmed target effect.

## Layout

| Change | Source | Guidance |
| --- | --- | --- |
| Commands and job I/O | [cmd](../cmd), [workerprocess](../internal/workerprocess) | [CLI rules](../cmd/.kb/worker-cli.md) |
| Collection and classification | [scan](../internal/scan), [observation](../internal/observation), [triage](../internal/triage) | [Rule changes](../internal/triage/.kb/classifier-changes.md) |
| Worker results and evidence | [operation](../internal/operation) | [Go contracts](../internal/.kb/backend-development.md) |
| Pinned reads and publication | [databranch](../internal/databranch), [ledger](../internal/ledger) | [Trust rules](../.kb/runtime-boundaries.md) |
| GitHub clients, decisions and FYIs | [github](../internal/github), [action](../internal/action), [notification](../internal/notification) | [Target writes](safety-model.md#target-write-admission) |
| Host sandbox and container runtime | [agent](../internal/agent), [agentruntime](../internal/agentruntime) | [Isolation](safety-model.md#evidence) |
| Unauthenticated Git commands | [checkout](../internal/checkout) | [Go boundaries](../internal/.kb/backend-development.md) |
| Repair, staging and validation | [repair](../internal/repair), [validation](../internal/validation) | [Repair lifecycle](remediators.md) |
| Dashboard API and UI | [dashboard](../internal/dashboard), [frontend](../frontend/src) | [View map](dashboard-design.md) |

## GitHub Actions contracts

The [workflow table](actions-pipeline.md#workflow-roles) maps each workflow to its
[worker commands](cli-guidelines.md). Workers return an [envelope](../internal/operation/envelope.go)
with run, operation and event IDs. The publisher authenticates the
[handoff](data-branch.md#trusted-result-handoff) and updates the checkpoint in the same commit.

## Tests and generated assets

The [snapshot fixture](../fixtures/snapshot/dashboard.json) covers persisted encoding.
Client tests use the [HTTP view](../internal/dashboard/view.go), which adds trust,
freshness and display fields. Browser tests cover interactions such as focus restoration.
See [test design](../.kb/test-design.md).

[Generate the frontend](../README.md#development) into the untracked
`internal/dashboard/dist/` before building Go. The [embedding test](../internal/dashboard/assets_test.go)
checks the index’s JS and CSS. The [image check](../.github/scripts/check-dashboard-image.sh)
checks the runtime user, entrypoint and configuration path.
