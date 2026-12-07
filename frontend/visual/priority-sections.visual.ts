import { expect } from "@playwright/test";

import { emptyDashboard } from "@monitor/test-dashboard";

import { test } from "./browser";
import { dashboard } from "./dashboard-fixture";

test("a refresh moves sections between groups while preserving a folded proposal draft", async ({ page }) => {
  await page.clock.install({ time: new Date(dashboard.collected_at) });

  let snapshot = dashboard;

  await page.route("**/api/v1/dashboard", (route) => route.fulfill({ json: snapshot }));
  await page.goto("/?action=action-approve-obs");

  const decisions = page.getByRole("region", { name: "Pending decisions", exact: true });
  const toggle = decisions.locator("summary").first();
  const guidance = decisions.getByRole("textbox", { name: "Revision guidance" });
  const empty = page.locator("details").filter({ has: page.getByText("Empty sections", { exact: true }) });
  const actionsURL = "https://github.com/orgs/snapcrafters/actions";

  await guidance.fill("Keep the upstream icon name.");
  await toggle.press("Enter");
  await expect(guidance).toBeHidden();
  await empty.locator("summary").press("Space");
  await expect(empty.getByRole("link", { name: "View GitHub Actions" })).toHaveAttribute("href", actionsURL);

  const run = dashboard.failed_runs[0];

  snapshot = {
    ...dashboard,
    testing_issues: [],
    requested_reruns: [{ ...run, rerun_requested_at: dashboard.collected_at }],
  };
  await page.clock.fastForward(60_001);

  const activity = page.getByRole("region", { name: "GitHub workflow activity", exact: true });

  await expect(activity.getByRole("table")).toContainText("Rerun requested");
  await expect(activity.getByRole("link", { name: "View GitHub Actions" })).toHaveAttribute("href", actionsURL);
  await expect(empty.getByRole("link", { name: "View GitHub Actions" })).toHaveCount(0);
  await expect(empty.getByText("Testing issues")).toBeVisible();
  await expect(guidance).toBeHidden();
  await toggle.press("Enter");
  await expect(guidance).toHaveValue("Keep the upstream icon name.");
});

for (const width of [1440, 864, 390]) {
  test(`review populated workflows above empty sections at ${width}px`, { tag: "@design" }, async ({ page }, info) => {
    const run = dashboard.failed_runs[0];

    await page.clock.setFixedTime(new Date(dashboard.snapshot_generated_at));
    await page.setViewportSize({ width, height: width === 390 ? 844 : 1000 });
    await page.route("**/api/v1/dashboard", (route) =>
      route.fulfill({
        json: {
          ...emptyDashboard,
          failed_runs: [run],
          in_progress_runs: [
            {
              id: 42,
              repo: "snapcrafters/ffmpeg-2404-sdk",
              name: "Build candidate snap",
              role: "release-to-candidate",
              status: "in_progress",
              updated_at: dashboard.collected_at,
            },
          ],
          requested_reruns: [
            {
              id: 43,
              repo: "snapcrafters/terraform",
              name: "Release to candidate",
              role: "release-to-candidate",
              run_attempt: 13,
              rerun_requested_at: dashboard.collected_at,
            },
          ],
        },
      }),
    );
    await page.goto("/");
    await expect(page.getByText("Empty sections", { exact: true })).toBeVisible();
    await expect(page.getByRole("main").getByRole("heading", { level: 2 })).toHaveText([
      "Failed GitHub workflows",
      "GitHub workflow activity",
    ]);
    await page.evaluate(() => document.fonts.ready);
    await page.screenshot({ path: info.outputPath(`priority-${width}.png`), animations: "disabled" });

    const activity = page.getByRole("region", { name: "GitHub workflow activity", exact: true });
    const failures = page.getByRole("region", { name: "Failed GitHub workflows", exact: true });
    const precedingTableEnd = await failures.getByRole("table").evaluate((el) => el.getBoundingClientRect().bottom);
    const tableStart = await activity.getByRole("table").evaluate((el) => el.getBoundingClientRect().top);

    const [headingStart, headingEnd] = await activity.getByRole("heading").evaluate((el) => {
      const { top, bottom } = el.getBoundingClientRect();

      return [top, bottom];
    });

    expect(headingStart - precedingTableEnd).toBeGreaterThan(tableStart - headingEnd);

    const rows = activity.locator("tbody tr");
    const innerDivider = width <= 768 ? rows.first() : rows.first().getByRole("cell").first();

    await expect(innerDivider).not.toHaveCSS("border-block-end-width", "0px");
    await expect(activity.locator("details")).not.toHaveCSS("border-block-end-width", "0px");
    await expect(rows.last()).toHaveCSS("border-block-end-width", "0px");
    await expect(rows.last().getByRole("cell").first()).toHaveCSS("border-block-end-width", "0px");
  });
}
