---
name: review-dashboard-ui
description: Review and iterate on the Snapforge dashboard using deterministic Playwright fixtures, responsive screenshots, and representative live staging pages. Use for visual polish, Pragma consistency, table overflow, navigation, fly-outs, timelines, information hierarchy, workflow drill-down, and artifact presentation. Do not deploy merely because a frontend review or source edit was requested.
---

# Review Dashboard UI

Read `frontend/AGENTS.md` before editing. It owns the current Pragma rules; this skill owns the repeatable review workflow and does not duplicate component guidance.

Start with the deterministic fixture suite from the repository root. First
launch the workshop, install the frontend dependencies and provision Chromium as
described in the [development instructions](../../../README.md#development).

```bash
workshop exec -- ./.agents/skills/review-dashboard-ui/scripts/review.sh
```

This runs `bun run test:visual`. Inspect every PNG in `frontend/test-results/`, not only the test exit status. The suite covers dashboard, configuration, workflow history, fly-out and expanded run views at desktop, 864px, 768px, and mobile widths, including overflow assertions.

When a user supplies a staging URL or asks for live validation, capture it at the
standard responsive widths too, from a workshop with tailnet access:

```bash
workshop exec -- ./.agents/skills/review-dashboard-ui/scripts/review.sh --live '<staging URL>'
```

Add each materially different URL with another `--live`. Live captures go under ignored `scratch/`; never commit them. Use an interactive browser or CDP when available to exercise expansion, row selection, back-navigation, artifact viewers, and resize behavior before capturing the relevant state. The command-line live capture is baseline evidence, not a substitute for requested interaction.

Review the screenshots as an operator journey:

- preserve the distinction between GitHub workflows, Snapforge/DBOS runs, findings, and human decisions;
- prioritize outcome, reason, repository, actionability, and artifacts over implementation names and durable-runtime mechanics;
- verify row clicks, explicit expand controls, fly-outs, parent navigation, and maximum drill-down depth behave consistently;
- check tables for alignment and horizontal overflow, timestamps for wrapping and semantic correctness, and timelines for spacing and hierarchy;
- inspect quiet, classification failure, remediation/artifact, in-flight, failed, completed, and cancelled states rather than polishing a single happy path;
- treat browser console errors, failed assets, clipped controls, inaccessible names, and incorrect responsive behavior as defects even when screenshots look plausible.

If the current fixtures do not represent the reported state, add the smallest realistic fixture and meaningful behavioral assertions before styling around it. After source edits, run the focused frontend checks from `AGENTS.md`, `git diff --check`, and inspect the new screenshots. Keep screenshots and generated `dist` files out of git.

Distinguish source completion from deployment completion. Invoke `$deploy-staging` only when the user explicitly requests deployment or clearly asks to inspect the updated live UI; after deployment, repeat the supplied and representative live journeys and confirm the new embedded bundle is served.
