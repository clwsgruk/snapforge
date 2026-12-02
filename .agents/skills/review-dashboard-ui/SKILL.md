---
name: review-dashboard-ui
description: Review and iterate on the Snapforge dashboard using deterministic Playwright fixtures, responsive screenshots, and representative live staging pages. Use for visual polish, Pragma consistency, table overflow, navigation, fly-outs, timelines, information hierarchy, workflow drill-down, and artifact presentation. Do not deploy merely because a frontend review or source edit was requested.
---

# Review dashboard UI

Follow the [frontend rules](../../../frontend/AGENTS.md). In the [project Workshop](../../../README.md#development), install dependencies, provision Playwright Chromium and run the [review helper](scripts/review.sh).

```bash
workshop exec -- ./.agents/skills/review-dashboard-ui/scripts/review.sh
```

The helper runs the default operator journeys (`bun run test:visual`), then the on-demand design suite (`bun run test:design`). In Workshop, either command can run independently from `frontend/`. The design suite generates the screenshots.

Inspect the desktop, tablet and mobile captures under `frontend/test-results/`. Follow a finding to its owner, logs, patch and staged diff. Check row navigation, overflow, keyboard focus, stale controls, accessible names and console errors. Add a small realistic fixture when the state under review is missing.

For requested live staging URLs, the helper accepts repeated `--live URL` arguments in a Workshop with tailnet access. Keep captures outside Git. Verify interaction in the browser when the task involves navigation. Run the frontend checks after edits. A staging deployment requires an explicit deployment request.
