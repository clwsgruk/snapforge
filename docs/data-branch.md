# Data branch and publication protocol

The public `clwsgruk/snapforge` repository stores durable state in
`refs/heads/data`. All logs, artifacts and data records are public.
The publisher owns the record paths and regenerates the dashboard from
accepted events.

## Records

The data branch starts at a signed, parentless commit containing a v2
`dashboard.json`. Its `initialized_at` identifies the start of this history.
New publications require an Actions run created at or after that time, including
when the producing job runs on a later attempt.

| Path | Contents |
| --- | --- |
| `dashboard.json` | Current checkpoint of coverage, findings, classifications, operations, decisions and controls |
| `runs/active-monitors.json` | Outstanding monitor attempts and the decision subjects each holds until remediation finishes |
| `runs/<run>/attempts/<n>/completion.json` | Immutable completion of remediation, with the monitor or maintenance attempt that confirmed it |
| `runs/<run>/completion.json` | Latest completed attempt for this run, including retries |
| `runs/<run>/inventory.json` | Immutable binding to the run's first available inventory |
| `runs/<run>/plan.json` | Repair and effect reservations, or the candidates held for inspection |
| `runs/<run>/attempts/<n>/scan/envelope.json` | Exact producer bytes, including the repository coverage and digests |
| `runs/<run>/attempts/<n>/scan/observations.zip` | One bounded archive of verified repository payloads |
| `runs/<run>/attempts/<n>/results/<phase>/<operation>.json` | Immutable handoff receipt, accepted outcome and child or classifier reservations |
| `runs/<run>/attempts/<n>/recovery.json` | Maintenance receipt for claims that received provisional outcomes |
| `runs/<run>/attempts/<n>/measurement.json` | Branch measurements and measured commit |
| `operations/<operation>/state.json` | Owner, lifecycle, transition history, repair usage, lineage and terminal event |
| `operations/<operation>/evidence/<event>/` | Public agent prompts and session records, and available repair patches, manifests and validator output |
| `events/<event>.json` | Publisher's immutable record of an event and its authenticated audit identity |

Choose a workflow run to inspect its inputs, plan and receipts. Choose an
operation to follow its progress across attempts. Use one signed data revision
for every lookup in a report. Each result, event and updated checkpoint becomes
visible in the same publisher commit.

## Scan coverage and claims

The first scan attempt saves the Tokenator inventory before collecting
observations. The publisher saves the same inventory shape at
`runs/<run-id>/inventory.json`. A rerun verifies the signed data head and
restores the pin at that commit. If the pin is absent, the monitor restores
the original immutable Actions inventory upload for this run. A failed trust
check, an invalid pin, or an unavailable original upload produces unavailable
coverage. Start a fresh run to discover changes in Tokenator.

The scan manifest identifies each returned repository with collection time,
completeness and a reason for any gap. A newer complete observation may
resolve an absent finding. Missing, incomplete and older results preserve
existing findings. Only current complete observations authorize new work.

The scan transaction reserves up to five exact-evidence classifier jobs.
The protected plan rechecks current coverage and classification before
reserving up to five repairs and ten automatic effects. A claim identifies the
bound finding and its input evidence or target intent. Its owner records
controller repository, workflow, ref, run and attempt. Another run can publish
new observations while a claim is active. A plan replay keeps its original
reservations and returns work still owned by that run. Claims created before
the default branch rename retain their original ref for audit and recovery.
New work runs on `main`.

To inspect a baseline, set the repository variable `SNAPFORGE_HOLD_ADMISSION`
to `true` before starting a fresh monitor. The planner publishes the eligible
candidates in `plan.json` and returns empty repair and effect matrices. Check
those candidates against live target runs, comments, fork branches and PRs.
Clear the variable and start another monitor to admit work. Rerunning the
held plan preserves its original decision.

The planner, plan replay and automatic worker check for an existing repair of
the same repository and finding. They defer duplicate work during a retry,
revision, staging, active proposal review or PR submission. A confirmed PR
covers the gap before the next repository scan. Later scans match its exact
number or the staged branch and commit. Other findings in the same repository
remain eligible. Closing a PR does not reset an already spent repair budget.

If an independent upstream PR already covers a specific failure, set the repository
variable `SNAPFORGE_DEFER_REPAIR_FOR_PR` to `<automatic-repair-id>=<PR-URL>`.
The planner records that deferral while a complete scan of the same repository
observes the PR open. Other findings and quick effects continue normally. Once
the PR closes, a fresh scan can admit the repair if the finding still qualifies.

## Trusted result handoff

One trusted producer uploads a bounded result. Its job dependency passes the
exact artifact ID and the SHA-256 digest of `envelope.json`. The caller
supplies the expected operation, phase and producing attempt. The publisher
derives the outer run ID from the workflow context and verifies GitHub's
artifact parent and trusted workflow metadata. The independently supplied
operation and phase distinguish sibling jobs in that run. Archive members
must match the declared names, sizes and digests.

Publisher-only reruns retain the original producing attempt. An already
committed handoff returns the same receipt even after the artifact expires.
Reusing that handoff identity with different bytes or an artifact ID fails.
The result receipt is committed with its audit entry and projection, and the
worker returns the revision that created it.

## Agent prompts and activity

The publisher stores each file under `operations/<operation>/evidence/<event>/`.
The operation JSON’s `public_evidence` entries identify the member path, size and SHA-256
digest. A classification publishes one `public/job-<job-id>-prompt.txt` and one
`public/job-<job-id>-session.json`. A classifier format correction uses the original task together with the validation
reason and bounded checkout observations. It has its own `-retry-session.json`. Repairs use `round-<n>` in place of the job ID, including
one optional correction for a missing or malformed result. The worker passes the
validation reason and the existing checkout to the correction session.

The prompt records the configured model, system message, user instructions and redacted
task. New prompts include the purpose-specific JSON Schema before the task JSON.
For `maintenance-agent-result-v2`, the worker validates each successful answer
against the embedded [classification](../internal/operation/schemas/classify.json) or
[repair](../internal/operation/schemas/remediate.json) schema. Sessions record the
checked purpose in `validated_for`. The optional `answer` contains the canonical
JSON when its public copy is safe and fits within 16 KiB. A retry or an older
session can have neither field. Each session records its model, status, result and redacted transcript.
For rejected classifier answers, the result can give a parser reason and one-based
line and column, or the schema field and received JSON type. The first invocation
keeps its diagnostic when a format retry succeeds. Older sessions show the
generic failure stage. Assistant
messages and allowlisted tool names and statuses retain their order. In records with
`transcript_format: indented-v1`, each continuation line of assistant text has one
leading tab so a quoted tool label stays part of the message. An indented line after a tool records its optional public summary. Shell summaries name recognized programs and selected literal arguments. File tools record the requested path and can include safe search patterns, filename filters and read ranges. Fetch summaries keep the origin and allowlisted public source or documentation paths. Failed sessions retain
commentary before a tool call or a subsequent assistant message. Rejected terminal answers,
reasoning, raw tool inputs and outputs, provider stderr and raw event streams stay private.
A session can include `patches` for completed file-editing tools. Each record contains the one-based tool call number, a workspace-relative filename and the provider-reported unified diff hunks. The worker and publisher check each diff and its call association. Each file can contribute up to 4 KiB of hunks, with 12 KiB total for file names and hunks. An oversized or unsafe diff is omitted in full. Historical sessions can lack arguments, messages or diffs.

The result is bounded to 16,384 characters. An indented transcript can hold 24,576 characters, with up to 8 KiB of tool details and a maximum of 512 bytes per detail. The USD cost sums
OpenCode's reported cost for each distinct completed step. An incomplete cost is recorded
as null. The dashboard loads files at the selected revision after publication. They remain
available after the workflow upload expires. [Operator instructions](dashboard.md#read-an-agent-prompt-or-activity-log)

## Validated repair candidate bundles

A validated repair publishes the exact candidate archive with its manifest,
patch and validator logs. The publisher verifies the candidate digest,
operation, attempt and every member before storing the archive and its
renderable patch and logs. Bounded redacted logs and public-safe rejected
patches can accompany a repair's round summaries. When validation is unavailable or
runs out of time, a recorded round can also retain its digest-bound candidate up to 2 MiB.
Only a validated candidate bundle is eligible for staging. Unpublishable patch content
is withheld rather than modified.

Staging reads the accepted candidate at a verified revision and verifies its
digest and exact tree. A separate staging receipt records the fork commit and
compare link. A revision restores the exact predecessor patch from the same
records. The repair upload expires after seven days. Staging and revision
can still use the durable candidate within its 60-day authorization window.
Stored evidence remains readable after that window closes. The dashboard evidence endpoint
resolves the operation and digest against its pinned snapshot and verifies
the retrieved bytes.

## Atomic Git Data API writes

For each direct publication attempt the publisher verifies the current head,
reads affected paths at that SHA and rechecks the result or proposed claims. It writes the changed
records and dashboard to a tree based on the observed tree, creates a commit
with the observed head as its single parent and updates the ref with
`force:false`. A competing writer causes a fresh read and reduction. After
an ambiguous response, a matching immutable receipt confirms the operation.

GitHub signs the publisher's commit. Readers check the top-level publisher
bot (ID `363120791`, type `Bot`, email
`363120791+snapforge-publisher[bot]@users.noreply.github.com`), the
`web-flow` committer (ID `19864447`, type `User`, email `noreply@github.com`),
and the verified signature. An API caller can supply author metadata.
The `data-publisher-only` ruleset reserves updates to the publisher App
(ID `5993255`) and requires linear history. Keep the publisher key in the
protected `data-publisher` environment.

Target effects and data publication are separate transactions. Recovery
uses Actions records to identify missing or uncertain outcomes. Confirm the
bound target effect before any follow-up write. See
[operational visibility](observability.md).

## One-time bootstrap

Dispatch **Publish state** on `main` with the **bootstrap** phase to create the
independent root and empty dashboard.

```bash
gh workflow run publish-state.yml --ref main -f phase=bootstrap
```

Bootstrap fails if `data` already exists. Ordinary publication requires an
existing trusted data head.
