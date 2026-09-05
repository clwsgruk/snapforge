# Dashboard visual design

Pending PR approvals include a review section with the original failed GitHub
run, an upstream comparison pinned to the proposal's exact base and staged commit,
the proposed fork branch, and the expanded Snapforge patch/log viewer. Branches
may move; the comparison and approval binding do not. Opening a PR is explicitly
distinguished from merging it. Internal artifact references and the workflow's
appended bookkeeping are not presented as the change description.

Review metadata is loaded from the action's durable proposal. Failure links use
the action execution's immutable input and original observation, including the
GitHub run attempt (`/actions/runs/<id>/attempts/<attempt>`). They never follow
a later rerun or the mutable latest-finding record. Missing attempt evidence is
reported as unavailable rather than linking to a potentially different attempt.
The failed-workflow table likewise links to the observed attempt. Missing, invalidated,
or mismatched proposal evidence disables UI approval while retaining inspection,
revision, and rejection controls. Existing backend decision authorization and
commit/patch/validation bindings remain authoritative.

The dashboard uses Pragma components and tokens, with application styles aligned
to Canonical LXD. The visual references are the supplied LXD 6.9 screenshots
(`scratch/lxd.png` and `scratch/compare.png`, intentionally untracked), the
[LXD 6.7 release screenshots](https://discourse.ubuntu.com/t/lxd-6-7-has-been-released/77656),
and the [official LXD UI source](https://github.com/canonical/lxd-ui).
These are design references, not a dependency on Vanilla Framework.

The shared shell uses a compact charcoal navigation rail, muted navigation labels,
separated icons, lighter headings, blue links, white tables with fine horizontal
rules, and green constructive primary actions. Statuses retain text alongside
coloured dots, so meaning does not depend on colour alone. Pragma's bundled Ubuntu
Sans and Ubuntu Sans Mono fonts are served locally. The status bar keeps the
application revision on the left and the browser's last update on the right.

Settings use secondary section navigation and a configuration/default/override
table. A pencil opens each editable override; clearing it restores the deployment
default after saving. Deployment-managed settings stay visible and locked. Drafts
are local until a revisioned save succeeds; cancel discards them. Enabling external
writes still requires explicit confirmation. The save bar occupies a separate
shell row above the status bar, outside the scrolling form. On narrow screens,
settings and audit rows stack without horizontal overflow.

Agent model (`CODEX_MODEL`), CPU quota, memory limit, process limit, and timeout
are editable runtime tuning. CPU quotas can be fractional; memory uses a whole
number of bytes or a `b`, `k`, `m`, or `g` suffix, with a minimum of 6 MiB.
Inputs are checked against the supported
[Podman resource formats](https://docs.podman.io/en/latest/markdown/podman-run.1.html).
Model names are free text rather than a hard-coded provider list. Changes are
resolved for each new runner request; requests already dispatched keep their
original options. Clearing an override restores the deployment baseline.

Profile names, images, commands, capabilities, network configuration, credential
mounts, service paths, and dashboard access policy remain deployment-managed.
They define execution identity, isolation, or service topology rather than tuning.
The monitor and host runner must run the same application release; see the
[runner contract](hermes-runner.md#runtime-tuning).

Cross-feature styling belongs in `frontend/src/styles.css`; feature styling stays
with its view. The Bun patch for `@canonical/react-ds-app@0.37.0` removes a React
special-key read and prevents navigation-only `parentUrl`/`depth` metadata from
being spread onto DOM elements. Reassess and remove it when upgrading Pragma to
a version containing the upstream fix.

Run the dashboard review skill's deterministic Playwright suite after changes.
Review every generated screenshot, not just assertions. Keep coverage for desktop,
tablet, mobile, editable/locked configuration, pending decisions, run history,
expanded executions, code previews, and audit history. The screenshots and built
embedded assets are generated evidence, not committed source.
