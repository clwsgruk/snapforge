---
name: review-dashboard-ui
description: Review Snapforge dashboard changes with Playwright operator journeys and responsive screenshots. Use for approved prototype comparisons, shared controls, Pragma layout, keyboard navigation, operation details, and repair evidence.
---

# Review dashboard UI

Follow the [dashboard development rules](../../../frontend/.kb/dashboard-development.md). From `frontend/` inside the [project Workshop](../../../README.md#development), use `TZ=UTC bun run test:visual` for operator journeys. For a layout review, run the design fixtures with Playwright Chromium installed and a fresh capture directory outside the checkout.

```bash
review_dir=$(mktemp -d /tmp/snapforge-ui-review.XXXXXX)
TZ=UTC bun run test:design --output "$review_dir"
printf '%s\n' "$review_dir"
```

Inspect the affected desktop, tablet and mobile captures. Follow a finding to its owning Actions attempt, repair logs, patch and staged diff. Check keyboard focus when opening and closing operation details, narrow-screen overflow and accessible control names.

When the user has approved a prototype, capture it and the implemented view at the same viewport width and in the same interaction state. Use comparable content, such as a transcript showing an assistant message and an expanded tool call. Compare the captures side by side for spacing, typography and visible content.

When a shared control changes, find each view that uses it and exercise the control there. For lists, include short or filtered results when the row count affects the control. For pagination, check that a populated single page still shows the controls with Previous and Next disabled.

For changes to history tables or fly-outs, inspect Agent Runs, Operations and Audit Log at 1440, 864 and 390 px. Compare the space below the header, row titles and metadata, selection, and narrow-screen labels. Run the shared row journey through the list, modal and expanded detail. Check pointer and keyboard opening, independent audit links, Tab containment, Escape and backdrop dismissal, browser Back and Forward, and focus on the originating filtered page. Inspect an expanded tool group across both modes and two audit events sharing an operation.

When a review includes a live operator URL, inspect the requested view there. Keep action submissions in the deterministic fixtures. After dashboard edits, build the frontend and run `bun run test:production` to check the shipped assets.
