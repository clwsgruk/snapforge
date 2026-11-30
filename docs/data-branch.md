# Data branch and publication protocol

Snapforge keeps its durable records on the data-only `refs/heads/data` branch of
the public `clwsgruk/snapforge` repository. The branch, Actions logs and
artifacts are world-readable. Producers therefore publish only values accepted
by `operation.Diagnostic` and the typed envelope contracts; credentials,
provider sessions, private configuration and unredacted excerpts are never
inputs to this protocol.

## Records

The publisher chooses every path. Producers cannot nominate paths or provide a
replacement `dashboard.json`.

| Path | Contents |
| --- | --- |
| `dashboard.json` | Versioned projection regenerated from records in the same commit |
| `scans/<scan-id>.json` | All coverage attempts for one `scan-<run_id>` and its inventory binding |
| `scans/<scan-id>/batches/<batch-id>.json` | Staged batch attempts and their run/operation bindings |
| `scans/<scan-id>/batches/index.json` | Path-based batch discovery index |
| `findings/<id>.json` | Current state of one stable finding |
| `proposals/<id>.json` | Reserved for validated repair proposals and their bindings |
| `decisions/<request-id>.json` | Reserved for bound human decisions |
| `operations/<id>.json` | Lifecycle, phases, lineage, retries and event references |
| `publication/cursor.json` | Artifact-created_at high-water mark and acknowledged artifact IDs in the overlap window |
| `publication/quarantine/artifact-<id>.json` | Collector-level rejected artifact receipt, separate from event dedupe |
| `stats/YYYY/MM/<event-id>.json` | Measurements and operation statistics, without prices |
| `audit/YYYY/MM/<event-id>.json` | Immutable event ID, canonical payload digest, acceptance and run reference |
| `audit/index/<event-id>.json` | Path-based dedupe receipt, independent of event timestamp |

Audit and statistics records are permanent. Open findings, pending decisions,
unresolved intents and active retry chains are retained regardless of age.
Unreferenced staged batches are retained for 60 days before becoming eligible
for garbage collection; referenced attempts remain durable. `publication/` and
`audit/index/` are reserved publisher path spaces, not producer-controlled
operation IDs.

Reads use raw Contents GETs for affected paths at one pinned SHA, never one
recursive tree. The audit and batch indexes make that possible without listing
whole directories. This avoids the roughly 100,000-entry recursive-tree
truncation limit. Weekly measurements include current-tree and dashboard bytes,
reachable-history bytes, file/commit counts, seven-day growth and pinned raw
snapshot fetch milliseconds. Measurement fetches all objects reachable from the
pinned data head into a disposable bare repository with packed object storage.
Seven-day growth starts at zero history when the branch is younger than seven
days. The newest measurement and its derived threshold flags appear as
`dashboard.json.latest_measurement`. Every event remains in monthly stats.
Dashboard bytes over 5 MiB flag archive planning and reachable history over
250 MiB flags a rotation review. The flags do not perform either operation.
When any single index reaches 10,000 entries, shard that index before its size
or read amplification becomes a bottleneck. Existing snapshot and
reachable-history thresholds remain independent triggers.

## Staged scan publication

Every monitor run derives `scan-<run_id>`. Its batch and reconcile envelopes
use `monitor.yml`, the same repository and run ID, and the same operation ID.
Batch attempts have fresh event IDs, status `running`, no outcome and no
`recorded_by`. Reconcile supplies the terminal coverage event, also without
`recorded_by`.

A batch artifact is **staged only** when published. It changes no observation or
finding until a coverage entry references the exact `(scan_id, batch_id,
run_attempt, result_digest)` tuple. `result_digest` is
`ScanBatchResult.Digest()` over canonical section JSON. Before applying it, the
reducer verifies all of the following:

- the Actions run repository, workflow and run ID match;
- the operation ID and inventory digest match;
- expected repositories are identical;
- the coverage returned set equals the batch's result repository set; and
- the coverage complete set equals the results whose `complete` flag is true.

A non-empty returned set requires `run_attempt` and `result_digest`. An empty
returned set has neither field, means no result was staged, and preserves prior
state. A batch claiming repositories outside its coverage entry is rejected.

Pending is per batch. Other referenced batches apply independently while a
missing reference is shown as `awaiting batch`. If the referenced result cannot
be paired within the 60-day envelope retention window, its repositories are
treated as not returned and the scan remains `scan-incomplete`. A result whose
`collected_at` is equal to or older than the stored observation has no effect,
including absent-finding resolution. A finding or classification ID already
owned by another repository quarantines the batch without a partial projection
effect. Repository `ConfigError.Scope` must equal that repository; empty scopes
are rejected so global errors cannot accumulate across scans.

Absent findings resolve only for a complete repository through an exact
coverage reference. Replaying an event ID with the same canonical payload digest
is acknowledged without another commit; reusing the ID with another digest is a
conflict.

## Automatic repair reservations

An exact coverage reference to a complete repository can reserve an initial
repair for an open finding with a current, authoritative non-transient
classification. The publisher commits the pending operation with the source
observation. The repository and finding derive a stable operation ID.
Reobserving the same finding preserves its existing operation. Delayed older
coverage cannot authorize a new reservation.

After the publisher confirms its coverage event, monitor reads the trusted data
head and dispatches up to five eligible reservations to `repair.yml` on
`gha`. Eligibility requires current complete repository coverage and the latest
classification. The dispatcher checks Actions history for the exact run name
and bot identity so a later scan can resume a missed dispatch. The dedicated
routing job has Actions write permission on the controller and runs when its
agent image digest is configured. The repair publisher requires the matching
reservation and the controller's GitHub Actions bot identity for an initial
automatic repair event. Operator requests retain their own identity and
approval protocol.

## Automatic reruns and FYI

The publisher commits an automatic effect reservation with a covered scan
observation. A reservation binds the scan, repository, finding, exact action
and intent. The repository and finding derive a stable operation and request
ID. Rerun reservations require an open first-attempt failure with a current
authoritative transient classification. FYI reservations require an open
testing issue or pull request in the current observation.

After the publisher confirms the scan's coverage event, monitor can dispatch
up to ten eligible reservations to `auto-apply.yml` on `gha`. The router uses
the issue or pull request's creation time to defer FYI work until the 24-hour
cooldown expires. The worker rechecks eligibility and publishes admission for
the exact Actions run and attempt. Only the first confirmed admission can
start a target write. Later runs can verify an existing effect with a read.
A missing target credential records a typed skip and returns the action to
the operator controls.

## Envelope artifacts and drain-all

Every producer artifact is a ZIP named `snapforge-envelope-<event-id>` with
60-day retention and **one file only**: `envelope.json`, at most 1 MiB, in the
versioned operation envelope format. There is no `origin.json`; producer JSON
is never an independent source of dispatch truth.

| Producer | Files and producer-supplied values | Binding derived from the Actions API |
| --- | --- | --- |
| Each `monitor.yml` batch job | `snapforge-envelope-<batch-event-id>` containing a running `scan_batch` envelope, its batch ID, expected repositories, observations/findings and classifications | `op-scan-<run_id>`, run identity, event, actor, attempt, `gha` provenance and compare result |
| `monitor.yml` reconcile | `snapforge-envelope-<coverage-event-id>` containing the terminal coverage `scan` envelope and batch references | The same scan operation and run identity, plus attempt-specific metadata |
| `measure.yml` | `snapforge-envelope-<measure-event-id>` containing a completed `measure` envelope | `op-measure-<run_id>` and all run/actor/provenance fields |
| `repair.yml`, `decision.yml`, `apply.yml` | One operation envelope whose subject, lineage, request and iteration match the dispatch | Operation binding parsed from the run's `display_title`; decision/apply also require `triggering_actor=snapforge-operator[bot]` |
| `auto-apply.yml` | Admission or outcome for a scan-reserved rerun or FYI | Exact automatic apply title, controller repository and original and triggering Actions bot IDs |
| `sweep.yml` | Its own terminal sweep envelope plus one section-free recovered envelope per outstanding operation, each in a separate artifact | The sweep's canonical run name; every recovered original run and `recorded_by` attempt is independently API-verified |

For non-scan/measure workflows, `run-name` is built from dispatch inputs and
therefore appears as `display_title` through the API:

```text
snapforge:<kind>:op=<operation-id>;repo=<owner/name>;finding=<finding-id>;proposal=<proposal-id>;action=<action-id>;request=<request-id>;parent=<operation-id>;retry=<operation-id>;iteration=<0-3>
```

Every field is present in canonical order; `-` is the explicit empty marker.
The fixed field sets are:

- repair: `op;repo;finding;parent;retry;iteration;request`;
- decision/apply: `op;repo;finding;proposal;action;request;parent;retry;actor;intent`;
- automatic apply: `op;repo;finding;action;request;parent;intent`;
- sweep: `op;repo;finding;proposal;action;request;parent;retry`.

Repair requires non-marker `op`, `repo`, `finding` and an `iteration` matching
`^[0-3]$`; `01` and `+1` are invalid.
Decision/apply require `op`, `repo`, `request`, `actor` and `intent`; `actor` must be in
the operator allowlist, currently only `jnsgruk`. Sweep requires `op`. IDs use
the operation identifier alphabet and `repo` is `owner/name`. Dashboard and
reconcile dispatchers must validate every input against that alphabet before
constructing `run-name`; reordering, missing fields and embedded `;key=` fields
are invalid. Scan and measure operation IDs are derived as `op-scan-<run_id>`
and `op-measure-<run_id>`. An operator scan uses
`snapforge:scan:request=<request-id>;actor=<operator-handle>`. The publisher
derives that request and human audit actor only for a dispatch from the
operator App, using both its API login and numeric ID. Manual and scheduled
scans carry no operator request. A maintainer rerun of an operator scan
preserves that binding using the original run actor and App user ID.

The intent hash binds the verb, subject ID, expected action binding and any
revision guidance digest. The publisher records the typed intent with the
decision operation and reserves an approved action for that request. The
reusable apply workflow inherits the operator-triggered decision run. Its
envelope carries that run's identity, the derived `op-apply-<request-id>`
operation ID, and the same intent. A successful effect adds one typed receipt
to the apply operation. The calling workflow confirms the event in
`audit/index/<event-id>.json` before continuing.

Terminal repair worker envelopes may include `repair_attempts`. The section
covers the consecutive iterations run after the dispatch's starting iteration,
up to the three-iteration budget. Each entry carries its outcome, ordered
timestamps, model usage and any redacted validator summary. Repair evidence
references use the same Actions run and attempt. A repaired operation projects
each observed iteration, and the publisher keeps model ID, token counts,
runner seconds and outcome in its monthly `stats` record with the operation,
event and run identity. The receipt and stats share one data commit. A replay
or a later staging phase adds no duplicate usage. Older envelopes may omit
the section. Sweep and other operation kinds cannot supply it.

Every artifact's `workflow_run.id` is resolved through the Actions API. Runs
must have an event allowed for their kind (`schedule` for monitor/sweep/measure,
`workflow_dispatch`, or the `workflow_call` parent case), must have
`head_repository.full_name=clwsgruk/snapforge` and `head_branch=gha`, and their
`head_sha` must compare `behind` or `identical` to `gha` (with `per_page=1`).
This check relies on the active `gha-integrity` non-fast-forward ruleset: a
force-push can otherwise make a previously trusted SHA unreachable and change
what the comparison proves. This excludes fork PR runs and unrelated refs. An envelope attempt may be any value from 1 through
`run_attempt`; the publisher fetches `/actions/runs/<id>/attempts/<n>` and
repeats path/event/head checks for that attempt. The API `triggering_actor`
becomes the envelope/audit actor after an optional actor field cross-check.

A sweep can record a terminal outcome for an outstanding non-sweep operation.
Its artifact comes from the sweep run named by `recorded_by`, while `run` names
the original worker attempt. The publisher resolves and verifies both runs and
both exact attempts, derives the original operation binding from the original
run, and derives the audit actor from the sweep. The exact original attempt must
be complete, and its Actions conclusion determines the permitted outcome.
The publisher sets the occurrence time from that attempt and accepts no result
sections or evidence from the sweep. Matching recoveries from two sweeps
acknowledge one transition. The publisher rejects a recovery for a superseded
worker attempt. A retained terminal result from the same run can replace a
fallback for that attempt or an earlier one, regardless of publication order.

Recovery looks up registered runs directly. For operations without a registered
run, it searches each relevant workflow on `gha` over at most seven days.
When a listing reaches the page limit, the sweep still processes the runs it
found and reports the capped workflows. Missing workflow or run metadata and
mismatched runs leave the affected operations awaiting reconciliation while the
sweep continues processing other operations. The summary includes the lookup
issue count and up to five affected names. An operation without a matching run
or whose run is still active also remains awaiting reconciliation.

Empty or malformed envelope JSON, and every other bad artifact or event,
receives a quarantine receipt with `accepted:false`, a `worker-error` outcome
and a Diagnostic-safe reason. Other artifacts and
the cursor continue. `dashboard.json.quarantined` lists the authoritative artifact/event ID,
reason, run and recording time. For collector artifacts this is `artifact-<id>`;
any event ID claimed by the artifact name is shown separately as unverified
`claimed_event_id`, never as the audit identity. To recover, inspect the reason, correct the
producer, and upload a new artifact with a new event ID (or remove the bad
artifact); never reuse a forged run as an approval. The snapshot keeps the 500
most recent quarantines, matching `MaxRecentAudit`; full receipts remain under
`publication/quarantine/`. Transient API failures do not advance the cursor and
are retried by the next publish run.

`dashboard.json.publication_backlog` records the oldest unprocessed artifact
time, lag seconds, page-cap exhaustion and retention gaps. Alert on this marker:
an outage longer than the 60-day artifact retention leaves expired evidence
that can never be reconstructed. The artifact-list `name=` filter is exact-match
only, so it cannot select the envelope prefix. Hitting the page limit publishes
current progress and marks lag instead of aborting or silently skipping it.

Every invocation drains **all** retained producers, not only its caller. The
collector pages `GET /actions/artifacts` newest-first back to
`artifact_created_at - 7 days`, then resolves each artifact's workflow run.
`publication/cursor.json` stores the newest artifact timestamp and acknowledged
artifact IDs in that overlap window. Acknowledged artifacts are skipped without
downloading; events also deduplicate by event ID. Late uploads from older runs
are therefore found independently of global run ID order. A cancelled publisher
leaves the old cursor and acknowledgements uncommitted, so the next run drains
the same artifact again.

## Validated repair candidate bundles

A repair that passes every parity validator produces a separate, deterministic
inner ZIP named `candidate.zip`. The operation envelope references its SHA-256
as redacted evidence with kind `repair-candidate`; the outer Actions artifact
contains that one file and uses 60-day retention. A rejected or incomplete
repair has no candidate bundle and is never eligible for staging.

The inner ZIP contains exactly these manifest inputs plus the logs they name:

| Path | Contents |
| --- | --- |
| `candidate.json` | Strict `snapforge-repair-candidate-v1` manifest (`operation.RepairCandidate`), at most 1 MiB |
| `candidate.patch` | Binary-capable Git patch whose SHA-256 equals `patch_digest` |
| `evidence/*.log` | Bounded, redacted validator output whose SHA-256 equals the corresponding `log_digest` |

`candidate.json` records `operation_id`, the complete controller `run`, the
1-based `repair_iteration`, target `repository` and `finding_id`, `base_sha`,
the observed `failed_head_sha` and `workflow_path` for workflow repairs,
`patch_digest`, exact Git `tree_sha`, native `snap_digest`, `pr_title`, `summary`
and the ordered `commits` plan. Each commit has a Conventional Commit `subject`,
non-empty `body` and exact repository-relative `paths`; every changed path occurs
exactly once. The manifest also records `agent.model`, non-negative input/output
tokens and runner seconds (never prices), and the ordered `validators` evidence.
Validator entries must be `github-workflow`, `snapcraft-architecture`,
`snapcraft-native-lxd` and `desktop-entry`, in that order, all with status
`passed` and architecture `amd64`. Each command records its name, exit code,
duration, evidence-relative log path and redacted log digest. A failed native
pack remains in the evidence when followed by successful cleanup and retry.
A repository without Actions workflows passes the workflow check without a
command. Agent transcripts, provider sessions, raw runner logs and credentials
stay outside the bundle.

A separate staging job starts after the publisher confirms the exact validation
event. The job reads its accepted audit and operation records at one trusted
data SHA. The candidate evidence stays bound to the original validation
attempt across a staging retry. Then the staging worker must:

1. call `remediation.VerifyRepairCandidateBundle` to strictly decode the
   bounded ZIP, reject extra, unsafe or oversized members, verify the patch and
   logs, and bind the ZIP digest and manifest to the exact repair envelope;
2. apply `candidate.patch` to a fresh checkout of `base_sha`, reproduce
   `tree_sha`, and verify that the complete commit plan reproduces the same tree;
3. require the four validator results and their bindings to this exact candidate;
4. re-read the target's default-branch SHA and verify the expected fork
   parent before pushing or reusing the deterministic branch.

An absent target-write credential produces a typed staging skip. The stage
result is a separate repair phase and preserves the validated outcome, attempt
and evidence. Successful staging projects one receipt and one approval action
with a binding covering the exact fork branch and commit, base, patch,
validation archive and evidence expiry.

The snap digest binds the native build used for validation; the snap itself is
not staged or archived. Staging must remain closed when the envelope is missing,
malformed, rejected, exhausted, timed out, or bound to any other patch or run.

A separate `repair-attempts` evidence artifact contains strict
`snapforge-repair-stats-v1` JSON for validated and unsuccessful repairs alike:
operation, resolved base, optional failed workflow head, outcome, iteration and per-attempt model, tokens,
runner seconds, patch digest and redacted validator summaries. It has no prices,
host paths, credentials or raw transcripts. Only `repair-candidate` evidence can
open staging; attempt statistics and diagnostics cannot.
The candidate and statistics artifact names include the Actions run ID and
attempt. A required evidence upload failure produces a retryable worker-error
envelope without the unavailable evidence references.

## Atomic Git Data API writes

The publisher uses no checkout of the data branch. For each attempt it:

1. resolves `refs/heads/data` and its commit tree for `base_tree`;
2. fetches `dashboard.json` and only affected operations, scans, batch indexes,
   audit indexes and the publication cursor by raw path at that same SHA;
3. reduces all unseen envelopes and creates blobs only for changed records;
4. creates a tree with `base_tree` set to the observed tree;
5. creates **one** `POST /git/commits` commit whose only parent is the observed
   head; and
6. updates the ref with `force:false`.

If another writer wins, the loser reloads, deduplicates, rechecks bindings and
reduces the same envelopes against the new head. After an ambiguous response,
the publisher looks up every event ID and digest. Matching receipts confirm
success, conflicting payloads fail, and missing receipts cause a bounded retry.

Commit creation never includes `author` or `committer` overrides. Through the Git
Data API, GitHub records the publisher App as author, `web-flow` as committer, and
a verified GitHub signature. Do not replace this with GraphQL
`createCommitOnBranch` or the Contents API without reviewing the different
identity shape it produces.

Readers must verify all of the following for a trusted data commit using
`GET /repos/clwsgruk/snapforge/commits/<sha>`:

- top-level `author.id` is `363120791`, `author.login` is
  `snapforge-publisher[bot]`, and `author.type` is `Bot`;
- `commit.author.email` is
  `363120791+snapforge-publisher[bot]@users.noreply.github.com`;
- top-level `committer.id` is `19864447`, `committer.login` is `web-flow`, and
  `committer.type` is `User`;
- `commit.committer.email` is `noreply@github.com`; and
- `commit.verification.verified` is `true`.

For example:

```bash
gh api "repos/clwsgruk/snapforge/commits/$SHA" --jq '{
  author_id: .author.id,
  author_login: .author.login,
  author_type: .author.type,
  author_email: .commit.author.email,
  committer_id: .committer.id,
  committer_login: .committer.login,
  committer_type: .committer.type,
  committer_email: .commit.committer.email,
  verified: .commit.verification.verified
}'
```

Author metadata can be set by any API caller. This check is a consistency and
tamper signal on top of the write ruleset, not proof by itself that the publisher
App created the commit.

The `data-publisher-only` ruleset targets `refs/heads/data`, blocks creation,
update, deletion and non-fast-forward updates by default, and requires linear
history. Its only bypass is GitHub App 5993255 (`snapforge-publisher`). The
publisher App installation is 187504655. No PAT, `GITHUB_TOKEN`, operator App or
other credential can update the branch. This is the real write guarantee; live
integration verified that an administrator's push was rejected. Exercise each
other non-App credential class as it becomes available and verify refusal too.

The reusable `publish-state.yml` job runs in the protected `data-publisher`
environment on `ubuntu-26.04`. Its `GITHUB_TOKEN` has `contents: read` only;
artifact/run/compare API reads use the publisher App token with `actions: read`,
and writes use that token with `contents: write`. Its private key is available
only from that environment on `gha`. The `snapforge-data-writer` concurrency
group uses `queue: max` and never cancels an active writer.

A `monitor.yml` job on the trusted `gha` ref calls the reusable workflow after
reconcile as follows. Caller inputs are optional invocation metadata only; they
do not limit drain-all collection. The called job declares `data-publisher`,
but GitHub only exposes that environment's secrets to a called workflow when the
caller passes `secrets: inherit`; without it the App key resolves to an empty
string. `inherit` also forwards repository-level secrets, so Snapforge keeps
every credential in an environment and none at repository level.

```yaml
  publish:
    needs: reconcile
    if: always()
    permissions:
      contents: read
    uses: ./.github/workflows/publish-state.yml
    secrets: inherit
    with:
      producer_run_id: ${{ github.run_id }}
      producer_run_attempt: ${{ github.run_attempt }}
```

## One-time bootstrap

`refs/heads/data` starts as an independent, data-only root commit containing
only a valid empty `dashboard.json`. It has no parent and imports no SQLite or
DBOS state. The coordinator dispatches the protected workflow once:

```bash
gh workflow run publish-state.yml --ref gha -f bootstrap=true
```

Equivalent local invocation, using a separately minted publisher App
installation token, is:

```bash
SNAPFORGE_PUBLISHER_TOKEN=<installation-token> snapforge publish --bootstrap
```

Bootstrap fails with `ErrBranchExists` if the ref already exists. Ordinary
publication before bootstrap fails with `ErrNoDataBranch` rather than creating a
root implicitly.
