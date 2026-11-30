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

Operation details and history come from the same snapshot poll. Keyboard-accessible
row buttons open details, focus enters the view and returns on close. Expanded
operation routes remove the index from the render tree; the fly-out preserves its
opener and Escape behavior. Outcome and diagnosis text come from the typed snapshot
fields rather than runtime error parsing.

## Repair attempts and operation phases

The operation fly-out opens the latest repair attempt and keeps earlier attempts
collapsed in chronological order. Every attempt retains its own validators,
diagnostic, candidate digest, Actions phases and evidence references. Evidence
shows its digest, run/attempt and expiry rather than implying that an expired or
missing artifact is available. The expanded operation exposes the same content as
the fly-out.

Retry lineage is a bounded path through `retry_of`, with the parent operation shown
separately. It is not a parent-workflow tree. Phases link to immutable run attempts
and specific Actions jobs. Explicit repair iterations determine attempt membership;
an unnumbered phase is reused for an attempt only when its recorded time interval
overlaps that attempt. Receipts and retry eligibility remain visible independently
of whether guarded controls are wired.

## Styling and verification

Shared styles belong in `frontend/src/styles.css`; feature styles stay with views.
The Bun patch for `@canonical/react-ds-app@0.37.0` filters navigation-only DOM
properties and removes a React special-key read.

Use the dashboard review skill's deterministic Playwright suite; inspect every
desktop/tablet/mobile screenshot across settings, decisions, operation history,
operation details, code and audit views. Screenshots and build assets remain untracked.
