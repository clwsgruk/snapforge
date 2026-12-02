# Architecture

GitHub Actions sequences collection, policy evaluation, remediation and publication.
The Go worker executes those jobs. The dashboard reads a verified projection and
dispatches operator requests. The public, data-only branch stores findings, claims,
evidence and receipts.

## Layout

| Code | Responsibility |
| --- | --- |
| `cmd/snapforge` | Actions worker commands and dependency wiring |
| `cmd/snapforge-dashboard` | Dashboard server entry point |
| `cmd/snapforge-ci` | Workflow pin and release tooling |
| `internal/scan`, `internal/triage`, `internal/observation` | Inventory, observations, finding identities and classification policy |
| `internal/operation`, `internal/snapshot` | Worker contracts and published dashboard schema |
| `internal/ledger`, `internal/databranch` | Reduce and reserve work, publish receipts, verify and measure data |
| `internal/action`, `internal/repair` | Evaluate operator intent, execute guarded effects, repair and stage |
| `internal/agent`, `internal/validation` | OpenCode runtime and parity validators |
| `internal/dashboard`, `internal/github` | Dashboard API and cache, operator dispatch, GitHub authentication and transport |
| `internal/workerprocess` | Actions environment, bounded file I/O and job outputs |
| `frontend/src/views/<feature>` | React and TypeScript views, styles and view-local tests |

Keep collection, classification, target effects and data publication in their
owning capabilities. Worker commands bind flags and compose them. Rulesets,
Actions environments and reusable job dependencies enforce credential and
handoff boundaries. Read the [workflow guide](actions-pipeline.md) for the
run graph and [safety model](safety-model.md) for those boundaries.

## GitHub Actions contracts

| Workflow | Entry points |
| --- | --- |
| `monitor.yaml` | `scan pin`, `scan observe`, `state report-monitor` |
| `repair.yml` | `classify claimed`, `repair admit`, `repair run`, `repair normalize`, `repair stage` |
| `decision.yml` | `action evaluate`, `action execute` |
| `publish-state.yml` | `state publish-result`, `state plan-monitor`, `state recover`, explicit `state publish` replay and `state bootstrap` |
| `maintenance.yml` | Protected recovery, explicit replay, `state measure` and measurement publication |
| `ci.yml`, `release.yml` | Source checks and packaging from a verified push revision |

`operation.Envelope` defines event, operation and producing run identities,
subject, lineage, outcome and typed evidence. Each outcome fixes the
applicable kinds, status and retry eligibility. The publisher verifies the
job's handoff and current claim before accepting a transition. The schema
retains historical envelope shapes for replay.

`snapshot.Dashboard` is the shared read model. The publisher derives it from
accepted records in the same commit. Workers read it through `databranch` to
verify claims and policy before acting. The dashboard adds browser polling and
server-side caching. See the [data protocol](data-branch.md) for storage paths,
receipt semantics and the commit transaction.

## Ownership and dependencies

- Put observation and classification policy in `scan` and `triage`. Rules
  report matches and the triage resolver determines authority and routing.
- Put target policy in `action` and `repair`. Workers re-read the exact claim
  and live target before mutations.
- Keep `ledger` independent of worker implementations. It verifies origin
  and reduces events against the current data head.
- Define narrow interfaces in the consuming package. Use a separately
  imported package for a distinct capability.

## Go conventions

Follow the [backend rules](../internal/AGENTS.md) and
[CLI conventions](cli-guidelines.md). Use package-qualified names, keyed
non-trivial literals and contextual errors. Keep worker command wiring in
`cmd/snapforge` and implementation in the owning package. Production Go
files stay under 500 lines. Keep substantially refactored functions under
75 lines and control flow at most two levels deep.

## Frontend conventions

Follow the [frontend rules](../frontend/AGENTS.md). Keep logic, components,
styles and tests with their view. Use `@monitor/*` across parent-directory boundaries
and use Pragma components and tokens directly. The app owns document layout,
routing and shared polling. Compare affected desktop and mobile layouts with
deterministic fixtures. Store review captures outside Git.

## Tests and generated assets

Colocate tests with the code that owns the outcome. A scan repository's
serialized size determines whether it fits. Check completeness at the exact
limit and verify the published digest against the bytes. A classifier
signature needs a log excerpt. Use a full replay when, for example, the
collector's choice of workflow path changes the verdict.

Keep shared fixtures in `fixtures/`. The persisted dashboard snapshot exercises
canonical encoding. The browser consumes the HTTP projection, which also
carries trust, freshness and control fields. Use that shape for component
tests. Exercise focus restoration in a browser and keep broad desktop and
mobile captures available for design review.

Source CI runs the test suites. The shipped dashboard must be able to open
the JavaScript and CSS referenced by its embedded index and read its
packaged config as the runtime user. The binary embeds the untracked bundle
under `internal/dashboard/dist/`.
Run the [development commands](../README.md#development) to generate and check it.
