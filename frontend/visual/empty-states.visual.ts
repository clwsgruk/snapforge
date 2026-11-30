import { expect, test, type Page } from "@playwright/test";

import { dashboard } from "./dashboard-fixture";

test.beforeEach(async ({ page }) => {
  await page.clock.setFixedTime(new Date("2026-09-18T09:12:00Z"));
});

const emptyPage = { runs: [], page: 1, page_size: 10, has_previous: false, has_next: false };

const tabs = [
  ["all", "All", "No operations recorded in this snapshot."],
  ["in-flight", "Active", "No active operations."],
  ["failed", "Failed", "No failed operations."],
  ["completed", "Completed", "No completed operations."],
  ["cancelled", "Cancelled", "No cancelled operations."],
  ["unknown", "Unknown", "No operations with an unknown outcome."],
] as const;

const capture = async (page: Page, name: string): Promise<void> => {
  await page.evaluate(() => document.fonts.ready);

  const extra = await page.locator(".app-content").evaluate((element) => element.scrollHeight - element.clientHeight);
  const viewport = page.viewportSize()!;

  if (extra > 0) await page.setViewportSize({ ...viewport, height: viewport.height + extra + 2 });

  await page.locator(".app-content").evaluate((element) => {
    element.scrollTop = 0;
  });
  await page.screenshot({
    path: `test-results/empty-${name}-${viewport.width}.png`,
    fullPage: true,
    animations: "disabled",
  });
};

const expectQuietRows = async (page: Page): Promise<void> => {
  for (const message of await page.locator(".quiet-empty").all()) {
    await expect(message).toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
    await expect(message).toHaveCSS("text-align", "start");
    await expect(message).toHaveCSS("border-left-width", "0px");
    await expect(message).toHaveCSS("border-bottom-width", "1px");
    expect((await message.boundingBox())!.height).toBeLessThan(85);
  }

  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(page.viewportSize()!.width);
};

for (const width of [1440, 864, 768, 390]) {
  test(`consistent empty sections and run tabs at ${width}px`, async ({ page }) => {
    const errors: string[] = [];

    page.on("pageerror", (error) => errors.push(error.message));
    page.on("console", (message) => {
      if (message.type() === "error") errors.push(message.text());
    });
    await page.route("**/api/v1/dashboard", (route) =>
      route.fulfill({
        json: {
          ...dashboard,
          findings: [],
          action_items: [],
          failed_runs: [],
          in_progress_runs: [],
          executions: [],
          operations: [],
          testing_issues: [],
          pull_requests: [],
          summary: {
            ...dashboard.summary,
            failed_count: 0,
            in_progress_count: 0,
            needs_review_count: 0,
            health: "healthy",
          },
        },
      }),
    );
    await page.route("**/api/v1/action-events?**", (route) =>
      route.fulfill({
        json: {
          ...emptyPage,
          events: [],
          facets: { repositories: [], actions: [], actors: [] },
        },
      }),
    );
    await page.setViewportSize({ width, height: 1000 });
    await page.goto("/");
    await expect(page.getByText("No decisions pending.")).toBeVisible();
    await expect(page.locator("td.quiet-empty")).toHaveCount(4);
    await expectQuietRows(page);
    await capture(page, "dashboard");

    await page.goto("/workflows");

    for (const [view, label, message] of tabs) {
      await page.setViewportSize({ width, height: 1000 });
      await page.locator(".workflow-tabs").getByRole("link", { name: label, exact: true }).click();

      const cell = page.getByRole("cell", { name: message, exact: true });

      await expect(cell).toHaveAttribute("colspan", "4");
      await expect(page.getByText("Page 1", { exact: true })).toHaveCount(0);
      await cell.hover();
      await expect(cell.locator("..")).toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
      await expectQuietRows(page);
      await capture(page, `runs-${view}`);
    }

    await page.goto("/audit-log");
    await expect(page.getByRole("cell", { name: "No actions found." })).toHaveAttribute("colspan", "4");
    expect(
      await page.locator(".audit-table-shell").evaluate((element) => element.scrollWidth <= element.clientWidth),
    ).toBe(true);
    await expectQuietRows(page);
    await capture(page, "audit-log");
    expect(errors).toEqual([]);
  });
}
