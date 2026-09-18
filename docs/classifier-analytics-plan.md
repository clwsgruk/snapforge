# Classifier analytics: implementation and interaction plan

Status: proposed, revision 2; reviewed against `4470b34` on 18 September 2026.
This document plans the feature. The accompanying
[interactive mockup](mockups/classifier-analytics.html) uses synthetic data and does
not connect to GitHub or change the live application.

Published review: [Botbin interactive proposal](https://botbin.io/4rt2tf).

## Outcome

Add **Analytics** as the fourth primary navigation item after Dashboard, Snapforge
runs and Audit log. Operators should be able to answer:

- Which infrastructure failures recur, and when?
- Which classifier matched, for which repository and failed job attempt?
- Exactly which retained log lines or annotations supported that match?
- Was the match selected, corroborating, weak, or part of a conflicting decision?
- Where is the original GitHub failure and its Snapforge assessment?

Start with occurrence counts and evidence. Do not label a match count as an outage
count, a confirmed root cause, or an infrastructure failure rate. Several jobs can
share one outage; several classifiers can match one job; successful jobs are not
currently available as a complete denominator.

## Current foundation and gaps

The evidence/policy refactor in `4783074`, followed by readability changes through
`4470b34`, completes most of the original prerequisite phase. Reuse it rather than
introducing a second evidence model or repeating the classifier split:

- The registry contains 20 deterministic `Rule` implementations with stable IDs and
  families. `Match` is a diagnosis; `Signal` is a resolved decision or agent result.
- `triage.PolicyRevision` is `triage-v14`; `EvidenceVersion` is independently `1`.
  Assessments persist `policy_revision`, and classification IDs now include policy.
- Job evidence carries original `LineSources`, segments, an evidence version and
  `OmittedDiagnostics`. Matches retain `EvidenceReferences` for logs or annotations.
- Pages, Snapcraft service/BadRequest, Launchpad and configuration diagnoses are
  split; the resolver preserves agreeing matches and all recovery constraints.
- Excluded dependent matrix jobs remain in audit results with `ExcludedReason`.
- `fixtures/triage/` is an active collection-to-persistence replay corpus with a
  registry coverage check. Old unconsumed fixtures have been retired.

`internal/features/maintenance/classification.go` already persists a
`classification-evidence` document containing policy revision, the run decision,
workflow path and `JobResult` records. Each job has its retained input, selected
decision, `Matches` and optional exclusion reason. `Matches` deliberately serializes
under the historical JSON key `signals`; it is not a list of selected decisions.
The separate `classifications` table stores the aggregate decision only. Counting
that table would count synthetic identities such as `job-consensus` and omit
corroborating classifiers. Finding identity also groups by workflow kind and SHA;
it is not an incident or job-attempt key.

Existing documents are immutable but `CreateDocument` appends a random suffix.
Retries can create multiple evidence documents, and the returned reference is
currently discarded by `classifyFinding`. A SQL index with explicit immutable
coordinates and idempotent writes is needed; application logs alone are unsuitable.
The policy-aware classification ID still does not replace an analytics attempt key:
it includes finding, observation, policy and selected identity, not the complete job
coordinates. Job evidence also does not yet carry failure completion timestamps.
Recording an evaluation error remains new work: `classifyFinding` currently returns
before persisting an assessment when triage fails.

`collection.latestFailingRunsByKind` selects current failures for maintenance.
It is deliberately not a historical census. An hourly scan can miss a failure
followed by success. Existing evidence supports an **observed failures** launch;
reliable longitudinal reporting additionally needs attempt-history ingestion.

## Counting and time contract

| Concept | Definition |
| --- | --- |
| Job attempt | Repository + GitHub run ID + run attempt + job ID. Persist all coordinates, head SHA and workflow path; never infer them from the current finding. |
| Evaluation | One immutable classification of a particular evidence snapshot, with policy revision, producer, evaluation time and evidence digest. |
| Canonical evaluation | First successfully persisted live assessment for a job attempt. Its original matches remain the default historical view. Errors do not become canonical. Incomplete assessments remain visibly incomplete. |
| Classifier match | One `(canonical evaluation, rule ID)` with `Matched=true`, regardless of whether it won. Repeated matching lines count once. |
| Unique failed jobs | Distinct job attempts represented by the filtered matches. These are not necessarily distinct runs or incidents. |
| Affected runs | Distinct repository/run IDs, with attempts counted separately only in the attempt metric. |
| Selected | The match whose ID supplies the resolved per-job decision's representative identity. Agreement can include several strong diagnoses; only the resolved `Signal` has authority. |
| Excluded job | An audit entry with `ExcludedReason`; retained for inspection but excluded from match, failed-job and incomplete-assessment metrics. |
| Decision | Persisted job and run results, separately from each rule's disposition. Human decisions are revisions, not classifier matches. |
| Failure time | GitHub job completion time, or run-attempt completion time if job time is absent. Store a time-source field. |
| Recorded time | When Snapforge persisted the assessment. If failure time is unavailable, expose recorded time as an explicit fallback. |

Default analytics uses original, as-recorded assessments. Polling, DBOS retries,
write/observe-mode changes and policy re-evaluations must not increase counts.
Subsequent evaluations remain accessible in the detail history but do not replace
canonical matches. A future “latest interpretation” view must be an explicit mode,
never a silent rewrite of historical trends. Backfill may designate a canonical
assessment only where none exists and must retain its provenance.

Default range: last 30 UTC calendar days including today, with today's bucket marked
partial. Date parameters are normalized to inclusive `from` / exclusive `to` UTC
instants. Charts group by failure time, not collection, evaluation or rerun time.
Each response shares one `as_of` snapshot so charts, totals and rows reconcile.

Persist the existing rule ID, family, policy revision and evidence version. There
is no independent per-rule revision today; use policy revision as the semantics
version and do not invent a revision of `1`. Per-rule versioning can be added later.
Family rollups use distinct job-attempt counts, not summed rule counts. Show policy
changes because changed detection can change trends.

The v14 splits need explicit lineage, not one-to-one aliases that rewrite history:

| Historical ID | Current rule identities |
| --- | --- |
| `configuration-blocked` | `runner-lxd-access`, `copilot-model-configuration` |
| `repository-configuration` | `retired-upload-artifact`, `snapcraft-architecture-conflict`, `desktop-duplicate-mimetype` |
| `github-pages` | `github-pages-unavailable`, `github-pages-state` |
| `launchpad-unavailable` | `launchpad-git-unavailable`, `launchpad-archive-unavailable` |
| `snapcraft-service` | Retained for ordinary service errors; BadRequest and unknown exceptions now have `snapcraft-bad-request` and `snapcraft-internal-unknown` |

Keep legacy IDs in historical filters. The retained `snapcraft-service` ID changed
scope, so even unchanged names require their recorded policy revision. A broad old
match cannot be assigned to a new specific rule without a separate, labelled replay.
Historical families must come from a versioned mapping or remain unknown; some old
rules span multiple current families.

## Screen and interaction design

### Overview

The existing charcoal rail and white Pragma content surface remain. Analytics has
no action badge: it describes history rather than pending work. Settings remains
in the navigation footer.

1. Header: “Analytics — Classifier matches across observed failures”.
2. Filters: repository, classifier, disposition, and date range; optional match-role
   and origin filters under More filters. Default includes every deterministic
   disposition; transient is a one-click preset. Agent diagnoses are an explicit
   separate producer filter; synthetic review/consensus IDs are not classifier options.
3. Summary: classifier matches, unique failed jobs, affected repositories and
   incomplete job assessments. Each metric uses the same active filters. Incomplete
   means evidence completeness, independently of whether a complete assessment needs review.
4. Daily trend of unique matching failed jobs, with a count axis, date labels and an
   accessible data alternative. No percentage delta until comparison coverage is known.
5. Classifier breakdown: stable ID, disposition, match count, unique repositories,
   last seen. Selecting a classifier filters the whole screen. Matched and selected
   counts remain distinct; an overlap explanation accompanies totals.
6. Recent matches: failure time, repository/job/attempt, classifier, match role,
   one or two triggering lines, and “View failure”. Rows open an evidence drawer.

Filters are shareable query parameters. Back/forward restores filters, pagination,
selection and scroll. Applying a filter resets pagination. Clearing filters is one
action. Server pagination is 25 rows, maximum 100; stable cursors include timestamp
and event ID. Repository and classifier facets include retired rules present in history.
Facet choices respect other filters but not their own current value.

### Match detail

A keyboard-accessible right drawer keeps the filtered table visible at desktop;
mobile uses a full-width dialog. Focus enters on open, Escape closes, and focus
returns to the originating row. A selected-match URL restores the detail on reload.

- Classifier name and stable ID; recorded family, policy revision and evidence
  version in metadata. No fictional per-rule revision.
- Repository, workflow, job, attempt, failure time and evidence completeness.
- The rule's disposition and whether it was selected, corroborating, weak or
  conflicting; the final job/run decision shown independently.
- **Matching evidence** first: supporting lines/annotations and their original
  positions, explicitly separating a trigger from context only when the recorded
  evidence supports that distinction. Current references do not encode spans or roles.
- **Retained input** second: bounded input supplied to the classifier, including
  workflow/job context and annotations; gaps explicitly marked. Never call this the
  full GitHub log. Older evidence without positions is labelled accordingly.
- Other matching classifiers and evaluation history. A conflict remains visible even
  when one individual rule says transient. Human overrides do not erase the record.
- Links to the exact GitHub job, pinned run attempt and existing Snapforge execution.
  If a coordinate is unavailable, show an unavailable label rather than invent a link.

Use the same external-link behavior as Audit log. Source links and evidence survive
finding resolution; GitHub log expiry does not remove locally retained snippets.

### Coverage and non-happy paths

Always show coverage start, latest successfully collected history watermark and
whether ingestion is current, catching up or partial. Missing coverage is not zero.
Empty filtered results offer Clear filters. No collected history explains when
recording starts. A failed refresh preserves existing data with a visible stale/error
notice. Expired/missing evidence retains the match row and source link. Long IDs and
diagnostics wrap; mobile rows stack without horizontal page overflow. Loading,
empty, stale, missing-evidence and overlapping-match states belong in visual fixtures.

## Evidence integration: delivered foundation and remaining detail

The false-context, combined-recovery and independent-cancellation regressions from
the review are now addressed and covered by tests. Keep their existing contracts.
Use `EvidenceReference.Kind` values `log` and `annotation`; line/segment positions
refer to the original log, and annotation indices are one-based within the retained
annotation input. `LineSources` describes retained input continuity. Do not rename
these persisted fields or introduce parallel source-kind enums in triage.

The remaining analytics detail is precision, not basic provenance. The resolver
currently maps supporting text back to all equal input lines. Transport evidence
also includes operation context. Consequently references are not necessarily a
one-to-one trigger list and there are no exact matched spans or trigger/context
tags. Initially label them **Matching evidence**, render all referenced locations,
and do not highlight an inferred substring as proven. Add explicit occurrence/role
references in rules only if precise trigger highlighting is required. The prototype
uses a single-line synthetic example whose supporting occurrence is unambiguous.

Retain `Job.Complete`, `OmittedDiagnostics`, evidence version and provenance validity
separately. The effective completeness used by triage also checks job identity and
source validity; `Complete=true` alone does not prove usable evidence. Capture that
assessment and its reasons at classification time rather than deriving it later
with a newer policy. Preserve run-level acquisition completeness as well.

Legacy unversioned excerpts remain readable with unknown positions. Unknown future
versions or malformed source arrays are unsupported/incomplete, not ordinary legacy
input. Agent evidence has no deterministic source-reference guarantee. Preserve it
as model-supplied explanation and keep it out of default deterministic counts.

## Persistence and recording

Use the existing SQLite database and state volume. Add a feature-owned analytics
read model; no separate log backend or metrics service is required for this scope.

| Proposed record | Important fields and constraints |
| --- | --- |
| `failure_attempts` | Stable job-attempt key; immutable repository/run/attempt/job/SHA/workflow/job URL/run-attempt URL; failure time and source; first/last observed; canonical evaluation ID. |
| `classifier_evaluations` | ID, attempt key, evidence document reference/digest, policy/application revision, evidence version, producer/profile, origin, recorded time, effective completeness/reasons, exclusion reason, job/run decisions including authority and all `Constraints`, execution ID, status. |
| `classifier_matches` | Evaluation ID + rule ID unique; recorded family, disposition/confidence, `HumanReview`, `ConflictsWithAutomatic`, match role/role provenance, typed recovery policy, validators, supporting `EvidenceReferences` and bounded display text. No match-level permission/authority flag. |
| `analytics_ingestion` | Per-repository history cursor/watermark, coverage interval, last success, gaps/errors and schema/backfill progress. |

Record evaluations even when no rule matches so unknowns, errors and classifier
coverage remain inspectable. Errors are evaluation outcomes, not fictional classifier
matches. Agent profile/version is recorded separately from deterministic rule identity.
`Family="agent"` matches share the audit shape today; separate them during ingestion.
Store excluded audit entries without creating match facts or inflating job counts.

The ingestion operation atomically writes the immutable assessment document, evaluation,
job/match rows and canonical references in one transaction. Integrate classification
storage into this operation rather than calling `CreateDocument` and ignoring its
reference. An idempotency key binds immutable run coordinates, policy, evidence digest
and producer; retries return the existing evaluation. Store all jobs even when the run
needs review. Do not add GitHub writes, network effects or analytics SQL inside rules.

The current resolver has no persisted per-match role. Selected identity can be read
from `JobResult.Selected`, but recovery constraints and a review decision do not by
themselves identify every conflict participant. Add a small additive resolution
explanation for new records: representative/supporting/weak/conflict/review-only and
reason, versioned with policy. Preserve `HumanReview` versus the conditional
`ConflictsWithAutomatic` distinction. Older records can say “matched; role unavailable”
rather than being reinterpreted from summary text. Authority remains on decisions.

Indexes: attempt uniqueness; failure-time/ID ordering; repository/time; rule/evaluation;
evaluation/attempt; and canonical-evaluation lookup. Validate representative queries
with SQLite query plans and a synthetic 100,000-job history. Avoid loading every JSON
document per page. Store input once per evaluation/job, not once per matched rule.

A transactional durable record is part of completing a classification; storage errors
must be retried, not silently dropped. Replay must not rerun an agent whose durable
result is already available. If integration makes that difficult, journal the resolved
assessment first and project it idempotently through a durable outbox before declaring
analytics coverage current.

## Collection completeness and historical recovery

**First delivery:** index new live assessments and migrate usable persisted
`classification-evidence` documents. Show the resulting coverage as observed, not
all GitHub failures. Existing live behavior and write gates remain unchanged.

Backfill is bounded, resumable and idempotent. Join each document to its immutable
classification/observation; verify repo, run ID, attempt, job and SHA. Do not use a
finding's current observation or current source URL. Deduplicate retry documents;
prefer the earliest successfully committed assessment. Keep ambiguous documents out
of canonical counts and report how many could not be linked. Preserve original policy
when available; otherwise record `legacy/unknown`, not today's revision. Missing
timestamps and evidence carry explicit quality flags.

The importer must accept pre-v14 `signals` entries shaped like `Signal` and v14
`signals` entries shaped like `Match`, preserving their different semantics and any
legacy authority field as historical metadata only. Read `policy_revision` directly
when available; an absent field is not proof of a particular historical policy.
Preserve `Signal.Constraints` alongside the historical `Recovery` field, validate
unsupported values without silently treating them as ordinary retries, and retain
`excluded_reason`. Do not count excluded matrix audit records as failed jobs. Extend
`classification_compatibility_test.go` and the existing persisted-assessment fixtures
instead of creating an incompatible analytics-only interpretation of these documents.

**Second delivery:** add an analytics-only history collection workflow with a cursor
per repository. Enumerate completed runs and all relevant attempts, including earlier
failed attempts of ultimately successful runs, with pagination and a configurable
overlap window. Advance a watermark only after all pages and attempts are persisted.
Retry incomplete reads and expose gaps/rate-limit delays. Deduplicate against live
records by immutable job-attempt coordinates. Separate this cursor and completeness
contract from current-finding selection.

Previously unseen historic attempts may be evaluated deterministically under today's
policy with origin `historical-replay`, preserving the actual failure time and current
evaluation time. They must never create maintenance actions, run agents, rerun GitHub
jobs or replace an original live assessment. Default views keep replay separate; an
origin filter can include it with a visible coverage note. Historical logs that expired
before collection are missing evidence, not “no rule matched”. GitHub API availability
and rate limits bound achievable historical completeness.

## API and ownership

Add `internal/features/analytics` for query contracts, aggregation semantics and
coverage presentation. `maintenance` owns recording orchestration; `triage` owns
evidence-backed results; `state` implements storage; `httpserver` adapts requests.
Declare new feature dependencies in architecture tests and keep them acyclic.
Frontend ownership is `frontend/src/views/analytics`; reuse the existing shell,
router, polling hook and appropriate shared components without importing another
page's private data model.

Proposed read-only endpoints:

- `GET /api/v1/analytics/classifiers`: filtered metrics, daily buckets, classifier
  breakdown, facets, coverage and shared `as_of` token.
- `GET /api/v1/analytics/matches`: filtered cursor page, pinned to the overview's
  `as_of`, with lightweight snippets and failure links.
- `GET /api/v1/analytics/matches/{id}`: full bounded evidence, immutable coordinates,
  sibling matches, job/run decisions and evaluation history.

Parameters: `repository`, `classifier`, `disposition`, `match_role`, `origin`,
`from`, `to`, `cursor`, `limit`, `as_of`. Validate enum values and dates; cap ranges
and page sizes; use parameterized SQL. Missing IDs return 404. Apply existing
dashboard authentication/access controls. Refresh serially, abort stale requests,
and preserve active filters and selected evidence while refreshing.

Diagnostic text must be escaped in HTML and sanitized at the display/storage boundary.
Keep useful host/path information while removing credentials, authorization headers,
URL userinfo and sensitive query parameters. Classification still evaluates the
original bounded input before redaction. Store a digest and redaction status; do not
claim the visible excerpt is byte-identical when redacted. Public mockups contain
only synthetic diagnostics and clearly labelled illustrative links.

Proposed retention: keep compact match metadata and redacted triggering evidence
indefinitely for trends; retain expanded bounded input for 180 days by default.
Make retention configurable. Full input expires explicitly without deleting counts.
Existing immutable evidence documents duplicate this input, so expiration must cover
all references/copies, including legacy documents; a new table's cleanup alone would
not enforce retention. Measure SQLite/backup growth before finalizing defaults.

## Delivery sequence and acceptance gates

0. **Delivered prerequisite — reuse and verify.** The v14 rule split, `Match`/decision
   separation, family catalog, evidence provenance, recovery constraints and replay
   corpus are in `4470b34`. They are dependencies of this plan, not new implementation
   work. No further general classifier restructure is required for analytics.
1. **Analytics contract adapter.** Finalize canonical counting, excluded/agent record
   handling, failure timestamps and effective completeness. Add a narrow resolution
   explanation for roles; use policy revision rather than inventing rule revisions.
   Label existing supporting references honestly; exact trigger spans are optional.
2. **Durable recording and migration.** Add schema/indexes, atomic idempotent writes,
   all-match capture and resumable legacy import. Start recording without UI or
   write permissions. A retried assessment produces exactly one canonical fact.
3. **Read API and Analytics UI.** Deliver filters, reconciled metrics/trend/table,
   drawer, exact failure links, coverage and URL state. The mockup is the interaction
   reference, not production code. Use installed Pragma components/tokens and locally
   served assets in the real frontend.
4. **History ingestion.** Add separate bounded read-only collection of attempts missed
   by live scans, explicit replay origin and coverage watermarks. Validate on a small
   repository set before extending the range.
5. **Operational validation.** Check query plans, retention, ingestion lag, backup size,
   persisted-count reconciliation and served UI assets after a separately requested
   deployment. Publish metric definitions and coverage limitations in durable docs.

These are separate reviewable changes. The storage and collector work dominate the
scope; the page is a moderate frontend addition. An observed-history release can land
before the historical collector without pretending to provide complete outage rates.

## Testing strategy

- Existing coverage to retain: `fixtures/triage/`, `TestCollectedClassificationReplay`,
  `TestClassificationReplaysCoverRegistry`, the collection-backed DBOS routing matrix,
  and triage/collection unit and fuzz tests already cover the diagnosed policy and
  continuity regressions. Extend these rather than rebuilding the old fixture plan.
- New contract tests: supporting evidence versus exact triggers, repeated identical
  lines, role explanations, agent isolation, excluded jobs and effective completeness
  when `Complete=true` but diagnostics were omitted or provenance is invalid.
- State tests: repeated scans, retries, observe/write mode, policy revisions and two
  classifiers on one job; ensure each classifier counts once and the job total once.
  Test transaction rollback, concurrent insert, canonical selection and immutable links.
- Migration tests: duplicate immutable documents, missing observation, ambiguous
  coordinates, malformed payload, legacy policy/time, and checkpoint restart. Include
  v13/v14 wire compatibility, rule splits, the narrowed `snapcraft-service` identity,
  empty/unknown recovery contracts and legacy versus unsupported evidence versions.
- Collector tests: pagination, failure then success between polls, all run attempts,
  overlapping windows, interrupted enumeration, expired logs and rate-limit recovery.
  Assert historical replay invokes no agent and no GitHub mutation.
- API tests: combined filters, historical/retired IDs, date boundaries, UTC buckets,
  stable pagination, same-snapshot totals, no-match evaluations, missing evidence,
  input validation, access controls and HTML/script-like log text.
- UI tests: filter/reset/back behavior, matching counts and chart, selected versus
  corroborating/conflicting roles, exact failure links, evidence/context distinction,
  expired input, empty/stale/loading states and keyboard focus return.
- Visual tests at 1440, 864, 768 and 390 pixels, with long logs and IDs, overview,
  filtered results and open detail. Check page overflow, console errors and assets.
- Complete the repository toolchain for implementation: `mise run install`,
  `mise run generate`, `mise run check`, `mise run test`; then frontend production
  smoke and visual verification. Keep generated bundles/screenshots out of git.

## Mockup review guide and remaining product choices

Use the prototype's **Overview**, **Transient only**, **Evidence detail** and
**Empty results** presets. Change classifier/repository filters and click a classifier
bar or “Inspect evidence”. The Implementation plan view contains this proposal.
Dates and counts are synthetic; external failure controls explain the proposed
pinned link rather than claiming to navigate to a real incident.

The principal choices for iteration are whether the trend leads with unique failed
jobs (recommended) or matches, whether the drawer has enough context, and whether
180-day expanded-input retention is appropriate. CSV export, provider-wide incident
grouping, success-rate denominators, alerting and arbitrary full-log search are later
work; they are not required to answer which rule matched which observed failure.
