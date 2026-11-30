import { expect, test } from "@playwright/test";

import { dashboard } from "./dashboard-fixture";

const measuredDashboard = {
  ...dashboard,
  snapshot_schema_version: "snapforge-dashboard-v1",
  snapshot_generated_at: "2026-11-30T12:05:00Z",
  data_sha: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  controller_repository: "clwsgruk/snapforge",
  collected_at: "2026-11-30T11:22:31Z",
  schedule: { cron: "17 * * * *", label: "hourly at :17 UTC, best effort", overdue_after_seconds: 7200 },
  scan_overdue: false,
  coverage: [],
  findings: [],
  classification_history: [],
  pending_actions: [],
  operations: [],
  action_items: [],
  executions: [],
  failed_runs: [],
  in_progress_runs: [],
  testing_issues: [],
  pull_requests: [],
  config_errors: [],
  trusted: true,
  stale: false,
  mutations_enabled: false,
  latest_measurement: {
    measured_at: "2026-11-30T12:04:00Z",
    measure: {
      tree_bytes: 4 * 1024 * 1024,
      dashboard_bytes: 6 * 1024 * 1024,
      reachable_history_bytes: 260 * 1024 * 1024,
      weekly_growth_bytes: 2 * 1024 * 1024,
      file_count: 1234,
      commit_count: 5678,
      snapshot_fetch_ms: 187,
    },
    snapshot_over_limit: true,
    history_over_limit: true,
  },
  summary: { repository_count: 0, failed_count: 0, in_progress_count: 0, needs_review_count: 0, health: "healthy" },
};

for (const width of [1440, 390]) {
  test(`branch measurement remains readable at ${width}px`, async ({ page }) => {
    await page.clock.setFixedTime(new Date("2026-11-30T12:06:00Z"));
    await page.route("**/api/v1/dashboard", (route) => route.fulfill({ json: measuredDashboard }));
    await page.setViewportSize({ width, height: 1000 });
    await page.goto("/analytics");

    const panel = page.getByRole("region", { name: "Data-branch growth" });

    await expect(panel).toBeVisible();
    await expect(panel.getByText("Over 5 MiB · archive planning flagged")).toBeVisible();
    await expect(panel.getByText("Over 250 MiB · rotation review flagged")).toBeVisible();
    await expect(panel.getByText(/did not compact the snapshot or rotate history/)).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
    expect(await panel.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
    await page.evaluate(() => document.fonts.ready);
    await panel.screenshot({ path: `test-results/branch-measurement-${width}.png`, animations: "disabled" });

    await expect(page.getByRole("heading", { name: "Collection status" })).toHaveCount(0);
    await page.goto("/workflows");

    const collection = page.getByRole("region", { name: "Collection status" });

    await expect(collection.getByRole("button", { name: "Scan now" })).toBeVisible();
    await expect(page.locator("footer.status-bar")).toContainText("2026-11-30T11:22:31Z");
    await expect(page.getByRole("heading", { name: "Data-branch growth" })).toHaveCount(0);
    await collection.screenshot({ path: `test-results/collection-operations-${width}.png`, animations: "disabled" });
  });
}
