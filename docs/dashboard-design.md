# Dashboard design

The dashboard uses Pragma components and tokens with
[Canonical LXD](https://github.com/canonical/lxd-ui) visual styling.

## Shell

- Compact charcoal navigation rail, muted labels and separated icons.
- Light headings, blue links, white tables with fine rules, green constructive actions.
- Status text alongside coloured dots; locally served Ubuntu Sans and Ubuntu Sans Mono.
- Bottom status bar: `Version: <commit>` on the left, followed by distinct
  `Observation`, `Snapshot generated` and `Browser refresh` times.

“Observation” is the latest repository observation, “Snapshot generated” is the
publisher's projection time, and “Browser refresh” is the latest minute-by-minute
browser poll. None is a countdown to the next scheduled collection.

## Settings

Secondary navigation selects configuration sections. Pencil controls edit local
drafts; revisioned saves persist overrides, cancel discards them, and clearing/saving
restores the baseline. Enabling writes requires confirmation. The save bar stays
above the status bar; settings and audit rows stack on narrow screens.

Failed saves attempt persistence/runtime rollback independently of browser cancellation.
Unresolved recovery disables writes and editing, displays the error, and requires
operator reconciliation; a restart is safe only after storage is verified.

Editable tuning: free-text model (`CODEX_MODEL`), fractional CPU, memory (whole bytes
or `b`/`k`/`m`/`g`, minimum 6 MiB), process limit and timeout. Saved values apply to
new runner requests, not dispatched work.

Profile names, images, commands, capabilities, networks, credential mounts, service
paths and access policy stay visible but deployment-managed. See the
[runner contract](hermes-runner.md#runtime-tuning).

## Approval review

Reviews show the failed attempt, GitHub comparison pinned to base/staged commits,
fork branch, change summary and expanded patch/log viewer. Approval creates a PR;
it does not merge it.

Metadata uses the durable proposal and immutable input/observation. Failure links
use `/actions/runs/<id>/attempts/<attempt>`; missing attempts show as unavailable.
Missing, invalidated or mismatched evidence disables approval, not inspection,
revision or rejection. The backend enforces [authorization](safety-model.md#dashboard-authorization).

Run details and histories poll serially and refresh after controls complete; stale
responses cannot replace the selected run. Keyboard-accessible row buttons open
details, focus enters the view and returns on close. Diagnosis text comes from the
backend; unfinished scans never display a successful “Quiet” result.

## Remediation output

The run fly-out opens on the latest agent attempt, with its summary and patch,
validation and agent-log tabs. Earlier attempts are collapsed in chronological
order. The expanded run keeps attempt navigation beside the same output; selecting
an attempt switches all its artifacts together and marks older output as superseded.
The submitted, validated attempt is labelled “Final result”. In-progress, failed,
cancelled and unconfirmed output remains explicitly distinct from validated output.

The API derives attempt membership from numbered persistence steps and the bound
agent/validation child workflows. These numbers are separate from DBOS execution
retry counts. Validation status and command-log associations come from the persisted
validation manifest, not workflow completion, timestamps or numbered file labels.
Identical content can belong to several attempts. A new attempt remains visible
before it produces artifacts; missing or expired evidence is not inferred as success.
Older records without reliable attempt provenance retain the existing artifact view.
History counts current patches separately from the number of agent attempts.

## Styling and verification

Shared styles belong in `frontend/src/styles.css`; feature styles stay with views.
The Bun patch for `@canonical/react-ds-app@0.37.0` filters navigation-only DOM
properties and removes a React special-key read.

Use the dashboard review skill's deterministic Playwright suite; inspect every
desktop/tablet/mobile screenshot across settings, decisions, history, execution
details, code and audit views. Screenshots and build assets remain untracked.
