# Architecture

GitHub Actions sequences collection, policy evaluation, remediation and publication.
The Go worker executes those jobs. The dashboard reads a verified projection and
dispatches operator requests. The public, data-only branch stores findings, claims,
evidence and receipts.

## Layout

| Code | Responsibility |
| --- | --- |
| `cmd/snapforge` | Actions worker commands and dependency wiring |
| `cmd/snapforge-agent`, `internal/agentruntime` | In-container entrypoint, OpenCode execution, answer validation and classifier correction |
| `cmd/snapforge-dashboard` | Dashboard server entry point |
| `internal/scan`, `internal/triage`, `internal/observation` | Inventory, observations, finding identities and classification policy |
| `internal/operation` | Producer envelope, identities, outcomes and evidence contracts |
| `internal/databranch` | Published record formats and paths, pinned reads, dashboard checkpoint, branch verification and measurement |
| `internal/ledger` | Authenticate handoffs, reduce results, reserve work and publish atomic transactions |
| `internal/action`, `internal/repair` | Evaluate operator intent, execute guarded effects, repair and stage |
| `internal/notification` | Shared FYI participation checks for scan and apply |
| `internal/agent`, `internal/validation` | Host-side sandbox, evidence collection and parity validators |
| `internal/dashboard`, `internal/github` | Dashboard API and cache, operator dispatch, GitHub authentication and transport |
| `internal/workerprocess` | Actions environment, bounded file I/O and job outputs |
| `frontend/src/views/<feature>` | React and TypeScript views, styles and view-local tests |

Worker commands bind flags and compose these capabilities. Rulesets,
Actions environments and reusable job dependencies enforce credential and
handoff boundaries. Read the [workflow guide](actions-pipeline.md) for the
run graph and [safety model](safety-model.md) for those boundaries.

## GitHub Actions contracts

| Workflow | Entry points |
| --- | --- |
| `monitor.yaml` | `scan pin`, `scan observe`, `state report-monitor` |
| `repair.yml` | `classify claimed`, `repair admit`, `repair run`, `repair normalize`, `repair stage` |
| `decision.yml` | `action evaluate`, `action credential-scope` and `action execute` |
| `publish-state.yml` | `state publish-result`, `state plan-monitor`, `state recover`, and `state bootstrap` |
| `maintenance.yml` | Protected recovery, `state measure` and measurement publication |
| `ci.yml` | Run source and image checks and publish the tested dashboard image from `main` |

`operation.Envelope` defines event, operation and producing run identities,
subject, lineage, outcome and typed evidence. Each outcome fixes the
applicable kinds, status and retry eligibility. The publisher verifies the
job's handoff and current claim before accepting a transition.

`databranch.Dashboard` is the shared read model. The publisher derives it from
accepted records in the same commit. Workers read it through `databranch` to
verify claims and policy before acting. The dashboard adds browser polling and
server-side caching. See the [data protocol](data-branch.md) for storage paths,
receipt semantics and the commit transaction.

## Ownership and dependencies

The scan collects observations and triage resolves matches into a classification
and route. The action and repair workers check the exact claim and live target
before acting. The ledger verifies origin and reduces events against the current
data head independently of either worker. Changes that cross these boundaries
also involve the [runtime trust rules](../.kb/runtime-boundaries.md).

## Go conventions

For package and interface ownership, Go style and tests for guarded effects,
see [backend development](../internal/.kb/backend-development.md). Changes to
worker commands and their callers follow the [CLI rules](../cmd/.kb/worker-cli.md).

## Frontend conventions

The application owns document layout, routing and shared polling. Each view owns
its logic, components, styles and tests. For Pragma composition, CSS ownership
and browser verification, see [dashboard development](../frontend/.kb/dashboard-development.md).

## Tests and generated assets

A scan repository’s serialized size determines whether it fits. A test at the
byte limit can check completeness and verify the published digest against those
bytes. A classifier signature needs a log excerpt. A collection replay can also
catch a workflow path that changes the verdict. [Test design](../.kb/test-design.md)

The [persisted dashboard fixture](../fixtures/snapshot/dashboard.json) exercises
canonical encoding. The browser consumes the HTTP projection, which also
carries trust, freshness and control fields. Component tests consume that shape.
Browser tests can observe focus restoration when the operator closes a detail.

Source CI runs the test suites. The shipped dashboard must be able to open
the JavaScript and CSS referenced by its embedded index and read its
packaged config as the runtime user. The binary embeds the untracked bundle
under `internal/dashboard/dist/`.
Run the [development commands](../README.md#development) to generate and check it.
