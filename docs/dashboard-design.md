# Dashboard design

The dashboard uses Pragma components and tokens with
[Canonical LXD](https://github.com/canonical/lxd-ui) visual styling.

## Shell

- Compact charcoal navigation rail, muted labels and separated icons.
- Light headings, blue links, white tables with fine rules, green constructive actions.
- Status text alongside coloured dots; locally served Ubuntu Sans and Ubuntu Sans Mono.
- Bottom status bar: `Version: <commit>` on the left, browser last update on the right.

Browser polling runs every minute. “Last refresh” and “Next refresh” describe that
polling; `collected_at` and snapshot age describe monitor observation, not the next
hourly collection.

## Settings

Secondary navigation selects sections of the configuration/default/override table.
Pencil controls edit overrides; clearing and saving restores the deployment baseline.
Drafts stay local until a revisioned save succeeds; cancel discards them. Enabling
external writes requires confirmation. The save bar sits above the status bar,
outside the scrolling form. Settings and audit rows stack on narrow screens.

Editable agent tuning: model (`CODEX_MODEL`), CPU, memory, process limit and timeout.
CPU can be fractional; memory accepts whole bytes or `b`, `k`, `m`, `g` suffixes,
minimum 6 MiB. Model names are free text. New runner requests use saved options;
already-dispatched requests keep theirs.

Profile names, images, commands, capabilities, networks, credential mounts, service
paths and access policy stay visible but deployment-managed. See the
[runner contract](hermes-runner.md#runtime-tuning).

## Approval review

Reviews show the original failed attempt, a GitHub comparison pinned to the exact
base/staged commits, the proposed fork branch and an expanded patch/log viewer.
Creating a PR is distinct from merging it; opaque artifact references and appended
bookkeeping are not change descriptions.

Metadata comes from the durable proposal and execution's immutable input/observation.
Failure links use `/actions/runs/<id>/attempts/<attempt>`; missing attempt evidence
is shown as unavailable. Missing, invalidated or mismatched proposal evidence
disables approval while retaining inspection, revision and rejection. Backend
[authorization and bindings](safety-model.md#dashboard-authorization) remain authoritative.

## Styling and verification

Shared styles belong in `frontend/src/styles.css`; feature styles stay with views.
The Bun patch for `@canonical/react-ds-app@0.37.0` filters navigation-only DOM
properties and removes a React special-key read.

Use the dashboard review skill's deterministic Playwright suite and inspect every
screenshot. Cover desktop/tablet/mobile, editable/locked settings, decisions, run
history, expanded executions, code previews and audit rows. Screenshots and embedded
build assets are generated evidence, not committed source.
