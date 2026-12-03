---
name: review-dashboard-ui
description: Review Snapforge dashboard changes with Playwright operator journeys and responsive screenshots. Use for Pragma layout, keyboard navigation, operation details, and repair evidence.
---

# Review dashboard UI

Follow the [dashboard development rules](../../../frontend/.kb/dashboard-development.md). From `frontend/` inside the [project Workshop](../../../README.md#development), use `TZ=UTC bun run test:visual` for operator journeys. For a layout review, run the design fixtures with Playwright Chromium installed and a fresh capture directory outside the checkout.

```bash
review_dir=$(mktemp -d /tmp/snapforge-ui-review.XXXXXX)
TZ=UTC bun run test:design --output "$review_dir"
printf '%s\n' "$review_dir"
```

Inspect the affected desktop, tablet and mobile captures. Follow a finding to its owning Actions attempt, repair logs, patch and staged diff. Check keyboard focus when opening and closing operation details, narrow-screen overflow and accessible control names.

When a review includes a live operator URL, inspect the requested view there. Keep action submissions in the deterministic fixtures. After dashboard edits, build the frontend and run `bun run test:production` to check the shipped assets.
