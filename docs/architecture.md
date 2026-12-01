# Architecture

Go packages under `internal/` own named capabilities. The worker and dashboard commands compose them, and GitHub Actions owns workflow sequencing, permissions, and credential scope. React and TypeScript views live under `frontend/src/views/`.

## Layout

```text
cmd/
  snapforge/               GitHub Actions worker commands
  snapforge-dashboard/     operator dashboard process
internal/
  action/                  operator decisions, target effects, and reconciliation
  agent/                   agent runtime, typed results, and sandbox
  architecture/            repository-wide dependency and workflow tests
  dashboard/               HTTP, browser view, cache, and operator dispatch
  databranch/              pinned reads, publisher verification, and measurement
  github/                  GitHub authentication, transport, and API mechanics
  ledger/                  accepted events, reduce, reserve, and publish
  observation/             repository facts, findings, and classifications
  operation/               worker envelopes, bindings, outcomes, and diagnostics
  repair/                  bounded candidate repair, validation loop, and staging
  scan/                    discovery, evidence collection, and coverage
  snapshot/                published dashboard schema and queries
  sweep/                   controller run recovery
  triage/                  classification rules and match resolution
  validation/              validator suites and reports
  workerprocess/           Actions environment and worker artifact I/O adapter
frontend/src/
  app/                     shell, routing and shared polling
  components/              shared shell and presentation components
  lib/                     API models used by multiple views
  views/<feature>/         page, tests, styles and feature-local components
  main.tsx                 application composition
  styles.css               document/application layout and shared additions
frontend/visual/           Playwright design review fixtures
```

Packages encapsulate capabilities. Files divide responsibilities. Classifiers,
remediators and validators use narrow interfaces, explicit registries and one
implementation per file. Triage rules report matches; its resolver owns authority,
review and recovery agreement. Collection preserves evidence provenance and adapts
redacted observations into deterministic triage inputs for Actions batches.
Subpackages require a separately imported domain boundary.

## GitHub Actions contracts

The GitHub Actions pipeline shares the following contracts.

- `internal/operation` defines the envelope every worker job reports for a
  scan, classify, repair, decision, apply, sweep or measure operation: event, operation
  and run identity, repair iteration, status, typed outcome, subject, evidence
  references, retry eligibility, lineage and request ID. Outcomes fix their
  status, retry eligibility and the kinds that may report them. Version 1 has
  no free-form payload. `Normalize` checks the envelope against the
  reporter's dispatch (operation, run, subject, lineage, request, repair
  budget and reporting run; an outcome implying a candidate attempt must
  use a new iteration) and turns empty, malformed, unredacted or
  mismatched worker output into a `worker-error` record, so invalid output
  can never claim success. Apply workers attach a typed `EffectReceipt` for PR,
  comment, rerun and cancellation results; this is the producer contract for the
  snapshot's typed receipt projection and contains only credential-free GitHub
  links and immutable target coordinates. A scan ID is `scan-<run_id>` and is stable across
  attempts of that monitor run; every event ID is fresh. Reusing that scan ID
  with another inventory digest is a conflict. Batch and reconcile
  envelopes must use `monitor.yml` and the same run repository and run ID,
  cannot use `recorded_by`, and batches use the same operation ID. For every
  envelope, the publisher independently requires the run repository, workflow,
  run ID and attempt to equal the producing artifact's Actions API run; only a
  sweep may instead use its `recorded_by` rules. Each batch reports a typed
  `scan_batch` section
  with scan ID, inventory digest, run attempt, batch ID, expected repositories
  and per-repository results. Batch envelopes are non-terminal `running`
  transitions with no outcome; reconcile's coverage event is terminal.

  Batch results are staged without changing observations or findings. A
  coverage batch with a non-empty returned set carries `run_attempt` and
  `result_digest`, the canonical SHA-256 digest of the accepted `scan_batch`
  section; an empty returned set has neither field and no staged result. The
  reducer applies a staged result only when coverage references its exact scan
  ID, batch ID, attempt and digest, the run identity and inventory digest match,
  expected repositories are identical, the returned set equals the result
  repository set, and the complete set equals the results with `complete=true`.
  A batch claiming repositories outside its coverage entry is rejected.

  Pending is per batch: each referenced result applies as soon as both sides
  are present, while its coverage entry reports `awaiting batch`. A referenced
  batch that never arrives within the 60-day envelope retention window is
  treated as not returned and the scan remains `scan-incomplete`. Unreferenced
  batches never apply; their staged records are retained for 60 days before
  becoming eligible for garbage collection, while referenced attempts remain
  durable. Absent findings resolve only through an exact reference for a
  complete repository. A staged result whose `collected_at` is equal to or
  older than the stored observation changes neither observations nor findings,
  including absent-finding resolution. Finding or classification IDs already
  owned by another repository reject the batch as a failure with no projection
  effect. Replays with the same event ID and canonical digest are idempotent.

  Reconcile reports expected/returned/complete repositories per batch.
  `outcome=completed` requires every expected repository to be returned and
  complete; all other coverage uses `scan-incomplete`. A batch has at most 10
  repositories and a defence-in-depth 256 KiB cap; each repository is at most
  24 KiB, with at most 128
  findings and classifications. Finding and classification summaries are at
  most 500 runes. IDs use the existing `finding-` and `classification-`
  prefixes, and classification evidence is at most four lines of 300 runes;
  complete excerpts belong in digest-bound redacted artifacts. Batch and
  reconcile producers mark overflowing repositories incomplete, preserving
  prior state instead of emitting an invalid envelope. Successful measurements
  carry a typed `measure` section with non-negative tree bytes, dashboard bytes,
  reachable-history bytes, weekly growth, file/commit counts and pinned snapshot
  fetch milliseconds. Every section has
  an independent encoded size cap. Scan strings, including nested observation
  and triage text, must pass `Diagnostic`; the publication walk fails closed
  on unhandled value kinds, and measure has no free-form text.
- `internal/agent` strictly decodes `maintenance-agent-result-v1`, discarding
  provider-nominated host paths and reading model/token usage only from the
  local OpenCode event adapter. Its digest-pinned image carries a trusted system
  profile with separate repair and triage models, OpenRouter's native provider
  and a `{file:...}` credential reference. The rootless Podman runner passes no
  Actions or GitHub credentials, mounts only the checkout, output and read-only
  provider key file, and never permits a remote container connection.
- `internal/operation` also defines `snapforge-repair-candidate-v1`. A validated
  candidate binds the exact patch, Git tree, native snap, commit plan, agent
  usage and redacted parity evidence to the repair envelope and candidate ZIP
  digest consumed by trusted staging. [Candidate bundles](data-branch.md#validated-repair-candidate-bundles)
  specifies the archive and staging checks.
- `internal/observation` owns the repository observation records used by both
  the typed scan body and the dashboard. Producers and readers import these
  records directly.
- `internal/snapshot` defines `dashboard.json`, the projection the publisher
  commits to the data branch. It carries the producer version, the
  best-effort schedule, whether target writes are enabled, scan coverage,
  per-repository observation times, operations with Actions-job phases,
  repair attempts and effect receipts, pending actions with any submitted
  request, controls with their bindings, analytics, settings and audit
  summaries. The canonical fixture is
  [`fixtures/snapshot/dashboard.json`](../fixtures/snapshot/dashboard.json).
- `internal/scan` fetches Tokenator once per discovery and gives
  every matrix leg the same immutable manifest and content digest. Workflow
  retries reuse the latest earlier manifest artifact rather than changing that
  digest. Each batch
  reports its own redacted observations, findings and deterministic
  classifications. Reconcile selects the newest valid attempt for each original
  batch and emits only inventory and expected/returned/complete coverage, with
  the accepted attempt and section digest. Missing batches leave those bindings
  absent and, with incomplete repositories, cannot resolve prior findings.
  The publisher records automatic repair reservations from verified complete repository
  results. After exact coverage publication, the monitor routes eligible
  reservations from the trusted dashboard snapshot.

  On deployments with the pinned agent image, complete verified batches can
  also reserve classification for an exact inconclusive failed attempt.
  `classify.yml` rechecks the current observation and redacted evidence digest
  before using the read-only OpenCode profile. A typed verdict passes through
  the publisher's independent current-observation check before it can create a
  repair or guarded rerun reservation.
- `databranch` resolves one data head and times only its raw pinned-SHA
  dashboard fetch. A bare repository fetched at that commit measures current-tree blob
  bytes and file count, reachable commit count and object bytes, and growth from
  the newest commit at or before the seven-day cutoff. Completed measure
  envelopes produce permanent monthly stats records and a latest-measurement
  dashboard projection. Dashboard bytes over 5 MiB and reachable history over
  250 MiB set review flags only; no compaction or rotation runs.
- `sweep` loads the outstanding operations at one pinned data head,
  finds missing run registrations through the run-name grammar, and re-reads the
  latest attempt before recording recovery. It leaves active attempts pending
  and records actual cancellation, timeout or
  interruption, and otherwise records `Outcome unknown` with the original run
  link. Deterministic recovery events carry the original operation binding and a
  sweep `recorded_by`. The publisher verifies both run attempts and drains all
  retained worker artifacts in the same pass, so an earlier real terminal event
  wins over the generic fallback and an interrupted publication replays without
  a second transition.

`snapforge-dashboard` authenticates as the operator GitHub App without consulting
CLI credentials. `dashboard` checks the data ref on every browser poll and uses `databranch`
to check publisher authorship, the web-flow committer, and GitHub signature.
It fetches raw contents only when the commit SHA changes. Its in-memory cache distinguishes initial fetch
failure from stale cached data. `dashboard` projects that cache into the existing
flattened dashboard response with operations, schedule and overdue state. A
same-origin, CSRF-verified action POST is dispatched as the operator App only
when that snapshot is fresh and trusted. The branch dispatcher owns the action
allowlist, fixed workflow mapping, request dedupe and canonical run-name inputs. Publisher identity mismatches
keep the projection visible and disable operator actions.

`decision.yml` accepts only `snapforge-operator[bot]` as its triggering actor.
The decision worker resolves a verified data-head snapshot and rechecks the
request's action, subject, expected binding, lineage and expiry before emitting a
typed outcome. A request ID already terminal in that snapshot replays its original
outcome before current policy is consulted. Proposal approval retains the repair
as its parent; an eligible repair retry uses `retry_of`. Stale and expired requests
produce no authorization for a later apply job. The canonical run-name and all
explicit worker inputs are constructed and validated by the dashboard backend.
The publisher rechecks the typed verb and binding at the commit head, reserves
one child operation, and updates available controls in the decision commit. The
workflow confirms that exact event before continuing. A scoped `actions: write`
job dispatches repair for revision or retry. Revision retains the predecessor's
used-iteration count and retry starts at zero.

For an effect, `decision.yml` calls the reusable `apply.yml` after publication.
The caller's authenticated Actions run binds the apply operation to the same
intent and request. The workflow serializes requests by target repository
through publication of the result. Apply rechecks the reservation and any
binding expiry before using the target credential, then publishes a typed
receipt. Only the apply effect step receives `SNAPFORGE_TARGET_PAT` from
`target-writes`. An absent credential produces `skipped-no-write-credential`.

The frontend Workflows feature consumes `operations` from that same response for
both its index and detail routes. It presents operation lineage, repair attempts,
receipts and Actions-job phases.
The view derives immutable run-attempt, job and artifact links from the recorded
coordinates. External operation links allow only HTTPS on `github.com` and strip
query parameters other than `pr=<digits>` and `check_suite_focus=true`; receipts
must also stay beneath their repository path. The branch view exposes its
configured `controller_repository`, with one legacy fallback constant in the UI.
Evidence uses a controller-workflow phase with the matching run and attempt and
links only redacted, unexpired artifacts. Repair phases associate by explicit iteration or, for unnumbered phases,
an overlapping recorded time interval. Typed outcome labels and reasons are
rendered directly rather than inferred from runtime error strings.

The controller repository is public, so envelopes, the data branch, job logs
and artifacts are world-readable. All published free text, including reasons,
attempt diagnostics, audit reasons and string settings, must be produced by
`operation.Diagnostic`, which strips terminal controls, redacts common
credentials and caps length. Validation rejects text that `Diagnostic` would
change instead of rewriting it; format and other Unicode default-ignorable
characters, and control characters other than newline and tab, are deleted so
they cannot split a credential. Published links must be HTTPS on `github.com`
or `raw.githubusercontent.com`, with no explicit port or credentials in any
component, including percent-decoded paths and fragments; the only query
parameters allowed are `pr=<digits>` and `check_suite_focus=true`.
Evidence names and kinds are redacted identifier characters; evidence must
point only to redacted material and say so with `redacted: true`, and
validation rejects any other reference, in envelopes and in the snapshot
alike. The snapshot publishes no credentials, no cost or price data and no
host-local dashboard configuration. The audit actor is a GitHub-style handle: the configured
operator handle (`jnsgruk`) for human decisions or the GitHub actor for
automated work, never an email address.

[Data branch and publication protocol](data-branch.md) specifies the record
layout, staged-batch authorization, origin bindings, durable cursor, atomic Git
Data writes, publisher-authored commit verification and one-time bootstrap.

## Ownership and dependencies

- Place rules and policy with the capability that owns the outcome. Classifier
  matches and their resolver belong to `triage`. Workflow envelope and run
  identity belong to `operation`. Concrete GitHub transport belongs to `github`.
- Consumer interfaces describe only the operations that consumer needs.
  `databranch` owns the trusted snapshot read. `dashboard` adds cache and browser
  behavior, and worker commands consume the published snapshot directly.
- Keep the publisher independent of worker implementations. `ledger` verifies
  artifact origin and commits reservations against the current data head. Worker
  admission and target pre-write checks enforce their own boundaries.
- The [architecture tests](../internal/architecture/dependencies_test.go) guard
  dependency direction and executable closures. Use named capability packages,
  with subpackages only for separately imported boundaries.

| Workflow | Worker commands | Owning packages |
| --- | --- | --- |
| `monitor.yml` | `scan discover`, `scan collect`, `scan normalize`, `scan reconcile`, `dispatch` | `scan`, `triage`, and the dispatched capability |
| `classify.yml` | `classify`, `dispatch` | `scan`, `triage`, `agent` |
| `repair.yml` | `repair prepare`, `repair admit`, `repair run`, `repair normalize`, `repair finalize`, `repair stage` | `repair`, `agent`, `validation` |
| `decision.yml`, `apply.yml`, `auto-apply.yml` | `action`, `dispatch` | `action`, `repair` |
| `sweep.yml` | `recover` | `sweep` |
| `measure.yml` | `state measure` | `databranch` |
| `publish-state.yml` | `state publish`, `state confirm`, `state bootstrap` | `ledger`, `databranch` |

## Go conventions

- Follow the Google Go style guide: lowercase package/file names, consistent short
  receivers, documented exports and contextual errors. Explain ignored errors inline.
- Avoid redundant names: `github.Client`, not `github.GitHubClient`.
- Keep process entry and root registration in `main.go`. In the worker, each
  first-level command family has one sibling production file for its phases
  and compatibility entry points. Commands bind flags and wire dependencies.
  Owning capabilities implement the operations. The dashboard composes its
  runtime from `cmd/snapforge-dashboard/main.go`.
- `workerprocess` is a process-boundary exception to capability ownership.
  It shares Actions run and output environment resolution and bounded worker
  artifact I/O. Its only internal dependency is `operation` for run identity.
- Use keyed non-trivial struct literals and named inputs for long parameter lists.
- Production files are at most 500 lines; split by responsibility within the package.
  Keep new and substantially refactored files under 750 lines and functions
  under 75 lines, including tests. Keep control flow at most two levels deep
  in each function, counting the function body as level zero.

## Frontend conventions

- Kebab-case filenames; colocated `*.test.ts` / `*.test.tsx`, not `__tests__/`.
- Keep components, hooks, styles and logic in the owning view.
- Use `@monitor/*` across parent-directory boundaries. Relative sibling imports are
  allowed; relative parent imports and convenience barrel files are not.
- History API routing belongs to the shell; business logic belongs to features.
- Use Pragma components/tokens directly, without a local compatibility layer.
- Target roughly 500 lines per file. Oxlint enforces 1,000 per file and 400 per
  function; formatting and lint rules come from the repository's Prism configuration.
- Separate declaration groups, control-flow blocks, and returns with blank lines.
  Consecutive single-line variable declarations can stay together; multiline
  declarations get breathing room. `frontend/vite.config.ts` enforces this with
  ESLint Stylistic's `padding-line-between-statements` rule loaded through Oxlint.
  From `frontend/` in `workshop shell`, run `bunx vp lint --fix` and `bunx vp fmt`;
  `bun run check` verifies it.

### Frontend style ownership

Styles belong to the component or view that owns their markup. Global styles
provide document/application layout and intentionally shared additions; shell
styles do not select feature internals. Shared presentation components require
two concrete consumers, while specialized charts, timelines, evidence rendering,
and table column layouts remain feature-local.

Use Pragma composition, variants, and tokens before adding custom rules. Passive
status indicators and other presentations without a matching Pragma surface use
semantic HTML and application-owned classes. Avoid blanket component restyling,
selectors coupled to upstream markup, and `!important`. An unavoidable upstream
override is narrowly scoped, owned alongside its consumer, and documents both
the limitation and the condition for removal.

CSS refactors use deterministic fixtures in `frontend/visual/` to compare affected
desktop and mobile layouts, with keyboard focus and overflow checks. Screenshot
capture alone does not prove visual equivalence. Keep review captures and reports
outside git.

## Tests and generated assets

Colocate `*_test.go`, normally in the same package. Use `t.Context()`, descriptive
failures and typed equality, not `reflect.DeepEqual`. Prefer named table cases for
similar inputs and explicit expected results. Keep ordered lifecycle tests as stories.
Use scoped error checks when the error is needed only within that check.
Test parsing, decoding, validation, redaction and other input handling with
[Hegel](https://hegel.dev/) property tests (`hegel.dev/go/hegel`), keeping named
examples only as regressions for specific past findings; Hegel's local example
database (`.hegel/`) is not committed.

Architecture style checks are lexical guardrails: selector spelling is checked
without resolving import aliases or local shadowing. They do not prove full
Google Go style conformance. Shared fixtures belong in
`fixtures/`; cross-package checks in `internal/architecture/`.

The binary embeds untracked build output from `internal/dashboard/dist/`, not
frontend source. See [development commands](../README.md#development).

Go references: [module layout](https://go.dev/doc/modules/layout),
[package names](https://go.dev/blog/package-names),
[consumer-owned interfaces](https://go.dev/wiki/CodeReviewComments#interfaces).
