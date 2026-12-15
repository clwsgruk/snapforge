---
name: review-dashboard-ui
description: Review Snapforge dashboard changes with Playwright journeys and responsive screenshots. Use for prototype comparisons, shared controls, Pragma layout, keyboard navigation and repair evidence.
---

# Review dashboard UI

Follow the [dashboard rules](../../../frontend/.kb/dashboard-development.md).
Run from `frontend/` inside [Workshop](../../../README.md#development) with Playwright Chromium installed.
Keep submissions in deterministic fixtures. Inspect requested live views read-only.

```sh
TZ=UTC bun run test:visual
bun run build
bun run test:production
```

For layout changes, capture the desktop, tablet and mobile fixtures outside the checkout.

```sh
review_dir=$(mktemp -d /tmp/snapforge-ui-review.XXXXXX)
TZ=UTC bun run test:design --output "$review_dir"
printf '%s\n' "$review_dir"
```

- **Layout** — Inspect spacing, typography, visible content, overflow, focus and accessible names.
  Compare approved prototypes at matching widths, content and interaction states.
- **Shared controls** — Exercise [each consumer](../../../docs/dashboard-design.md).
  Check filtered and short lists, including disabled Previous and Next on a populated single page.
- **History** — Run the [shared journey](../../../frontend/visual/history-detail-journey.ts)
  on all three lists. Compare rows, metadata, selection, fly-out and expanded view at
  1440, 864 and 390 px. Test pointer and keyboard opening, separate audit links,
  Tab containment, Escape, backdrop, Back, Forward and focus on the original filtered page.
  Include two events for one operation, a classifier retry and an expanded tool group.
- **Repair** — Follow a finding to its Actions attempt, validator logs, patch and
  [staged diff](../../../docs/dashboard.md#review-or-approve-a-repair).
