# Data branch and publication protocol

The publisher stores public records and the dashboard checkpoint on
`clwsgruk/snapforge` at `refs/heads/data`. [Pin one signed commit](action-history.md)
for every lookup in an investigation.

[Records](#records) · [Reservations](#scan-coverage-and-claims) · [Handoffs](#trusted-result-handoff) · [Sessions](#agent-prompts-and-activity) · [Candidates](#validated-repair-candidate-bundles) · [Trust](#atomic-git-data-api-writes) · [Bootstrap](#one-time-bootstrap)

## Records

| Path | Contents |
| --- | --- |
| `dashboard.json` | v2 checkpoint of coverage, findings, classifications, operations, decisions and controls |
| `operations/<operation>/state.json` | Owner, phases, events, lineage, budget and receipts |
| `operations/<operation>/evidence/<event>/` | Public agent and repair evidence |
| `events/<event>.json` | Immutable audit record, identity and acceptance decision |
| `runs/active-monitors.json` | Outstanding attempts and withheld decision subjects |
| `runs/<run>/inventory.json` | Run’s immutable Tokenator pin |
| `runs/<run>/plan.json` | Reservations, deferral counts or held candidates |
| `runs/<run>/completion.json` | Latest completed attempt |

Under `runs/<run>/attempts/<n>/`, use the **producing attempt** even when
publication happened on a later rerun.

| Relative path | Contents |
| --- | --- |
| `scan/envelope.json` | Producer bytes, repository coverage and digests |
| `scan/observations.zip` | Verified repository observations |
| `results/<phase>/<operation>.json` | Immutable handoff receipt, acceptance, outcome and child or classifier reservations |
| `completion.json` | Immutable confirmation by the monitor or maintenance |
| `recovery.json` | Maintenance receipt for provisional outcomes |
| `measurement.json` | Branch metrics and measured commit |

To verify an observation, find the entry in `scan_result.repositories`.
Hash its exact `repository` string with SHA-256, without a newline.
Read `repositories/<lowercase-hex-hash>.json` in the ZIP and compare the
member’s byte digest with the entry’s `digest`. [Archive contract](../internal/operation/scan_result.go)

## Scan coverage and claims

The first attempt pins inventory before collection. Reruns verify the signed head
and restore the pin there. Only an absent pin permits fallback to the original
immutable Actions upload. An invalid pin, trust failure or missing fallback leaves
coverage unavailable. Start a fresh [monitor](actions-pipeline.md) to repin.

Only a current complete repository observation authorizes new automatic work or resolves
a missing finding. Older, partial or missing observations preserve existing findings.

The scan reserves classifier jobs. The [planner](../internal/ledger/monitor_plan.go)
rechecks coverage and verdicts before reserving repairs and effects. Claims bind
the finding and evidence or intent to a controller repository, workflow, ref,
run and attempt. Replay retains eligible work still owned by that run.

### Why a repair was deferred

- A dismissal or existing automatic operation covers the same finding. Closing
  a PR does not replenish spent rounds.
- Planning, replay and worker admission check [other repairs and PRs](../internal/databranch/repair_coverage.go)
  for this repository and finding, excluding the pending claim itself. This includes
  retries, revisions, staging, active review and PR submission.
- A confirmed PR covers the gap before the next repository observation. Later scans
  match its number or the staged branch and commit. [Run limits](actions-pipeline.md#follow-a-monitor-run)
  can also defer work. Aggregate counts alone cannot identify a specific finding.

### Control admission

Set repository variables before a fresh monitor.

| Variable | Effect |
| --- | --- |
| `SNAPFORGE_HOLD_ADMISSION=true` | Save eligible repairs and effects under `held` in the plan and return empty work matrices. Check targets, comments, branches and PRs. Clear the variable and start a new run to admit work. Replaying the held plan preserves it. |
| `SNAPFORGE_DEFER_REPAIR_FOR_PR=<automatic-repair-id>=<PR-URL>` | Defer this repair while a complete scan sees the independent upstream PR open. Other work continues. After closure a fresh scan can admit eligible work. |

## Trusted result handoff

1. The producer passes the artifact ID and SHA-256 digest of `envelope.json`
   through job outputs. The caller supplies the expected operation, phase and
   producing attempt. Workflow context supplies the outer run ID.
2. The [publisher](../internal/ledger/direct_publish.go) checks workflow and artifact
   parentage, names, sizes, digests and current claim. The original run’s
   `created_at` must be at or after the checkpoint’s `initialized_at`, even on rerun.
3. Publication commits the receipt, event and checkpoint together. Replaying
   the same handoff returns the original receipt and revision after upload expiry.
   A changed artifact ID or digest fails.

## Agent prompts and activity

Follow the operation’s `public_evidence` references by event, member, size and
SHA-256. Names start with `public/job-<job-id>-` for classification or
`public/round-<n>-` for repair.

| Suffix | Interpretation |
| --- | --- |
| `prompt.txt` | Host-rendered model, instructions, schema and redacted task |
| `session.json` | First invocation, status, transcript, result and cost |
| `retry-session.json` | Separate correction with its own outcome and usage |

For `maintenance-agent-result-v2`, `validated_for` identifies the purpose checked
against the [embedded schemas](../internal/operation/schemas). Safe canonical
`answer` JSON is optional and capped at 16 KiB. Earlier sessions may lack both
fields. Classifier rejections retain fixed diagnostics with parser positions or
known fields and types. USD cost sums distinct completed steps and is null if incomplete.

- [Session text](../internal/operation/agent_session.go) allows 16,384 result characters
  and 24,576 transcript characters. In `indented-v1`, a tab continues assistant
  text or introduces a tool summary. [Tool details](../internal/operation/agent_tool.go)
  allow 512 bytes each and 8 KiB total.
- [Edit evidence](../internal/operation/session_patch.go) links workspace paths and
  unified diff hunks to one-based completed tool calls. Limits are 4 KiB per file
  and 12 KiB overall including paths. Unsafe or oversized diffs are omitted in full.

[Read a session](dashboard.md#read-an-agent-prompt-or-activity-log) · [Public evidence rules](safety-model.md#evidence)

## Validated repair candidate bundles

The [candidate ZIP](../internal/operation/candidate_bundle.go) contains `candidate.json`,
`candidate.patch` and declared redacted validator logs. The publisher verifies
operation, attempt, archive digest and members. Only a validated bundle can stage.
Rejected rounds, unavailable validators and exhausted time budgets can leave
safe supplemental patches up to 2 MiB. Unsafe patches are withheld in full.

Staging rechecks the digest and exact tree, then records the fork commit and
comparison separately. Revisions restore the predecessor patch. The Actions upload
expires after seven days. The durable candidate remains eligible for staging or
revision for up to 60 days, and readable after expiry. [Repair recovery](remediators.md#recovery-and-support-operations)

## Atomic Git Data API writes

The publisher reads affected paths at the verified head, checks the transition
and creates a commit with that head as its sole parent. It advances the ref with
`force: false`. On contention, reload and re-evaluate. After an ambiguous response,
check the immutable receipt. [Target writes](safety-model.md#target-write-admission)
are separate transactions.

[Readers](../internal/databranch/read.go) require a verified signature and match
the IDs, logins, types and emails of `snapforge-publisher[bot]` (363120791) and
committer `web-flow` (19864447). Author metadata alone is insufficient.
The `data-publisher-only` ruleset requires linear history and reserves writes
to the publisher App (5993255). [Runtime rules](../.kb/runtime-boundaries.md)

## One-time bootstrap

From the controller checkout, create the signed, parentless root and empty checkpoint.

```sh
gh workflow run publish-state.yml --ref main -f phase=bootstrap
```

Bootstrap refuses an existing `data` branch. Normal publication requires a trusted head.
