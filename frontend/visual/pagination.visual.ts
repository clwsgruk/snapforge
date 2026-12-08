import { expect, type Locator, type Page } from "@playwright/test";

import { analyticsDashboard, failedJob } from "./analytics-fixture";
import { test } from "./browser";
import { actionEventPage, dashboard } from "./dashboard-fixture";

const expectPagerFlushWhileScrolling = async (page: Page, pager: Locator): Promise<void> => {
  await expect(pager).toBeVisible();

  const content = page.locator(".app-content");

  const scrollTop = await content.evaluate((el) => {
    el.scrollTop = (el.scrollHeight - el.clientHeight) / 2;

    return el.scrollTop;
  });

  expect(scrollTop).toBeGreaterThan(0);

  const edge = await content.evaluate((el) => el.getBoundingClientRect().bottom);

  expect(
    await pager.evaluate((el, bottom) => {
      const { left, width } = el.getBoundingClientRect();

      return el.contains(document.elementFromPoint(left + width / 2, bottom - 1));
    }, edge),
  ).toBe(true);
};

for (const width of [1440, 864, 390]) {
  test(`audit pagination aligns with the table at ${width}px`, { tag: "@design" }, async ({ page }, testInfo) => {
    const repository = actionEventPage.events[0].repository;
    const revision = "a".repeat(40);
    const events = Array.from({ length: 25 }, (_, id) => ({ ...actionEventPage.events[0], id: String(id) }));

    await page.clock.setFixedTime(new Date("2026-11-30T12:05:00Z"));
    await page.setViewportSize({ width, height: 800 });
    await page.route("**/api/v1/dashboard?**", (route) => route.fulfill({ json: dashboard }));
    await page.route("**/api/v1/action-events?**", (route) => {
      const params = new URL(route.request().url()).searchParams;
      const last = params.get("page") === "2";

      expect(params.get("repository")).toBe(repository);
      expect(params.get("revision")).toBe(revision);
      expect(params.get("page_size")).toBe("25");

      return route.fulfill({
        json: {
          ...actionEventPage,
          events: last ? events.slice(0, 2) : events,
          page: last ? 2 : 1,
          has_previous: last,
          has_next: !last,
        },
      });
    });
    await page.goto(`/audit-log?repository=${encodeURIComponent(repository ?? "")}&revision=${revision}`);

    const nav = page.getByRole("navigation", { name: "Action history pages" });
    const next = nav.getByRole("link", { name: "Next page" });

    await expect(nav.getByRole("button", { name: "Previous page" })).toBeDisabled();
    await expect(nav.getByText("Page 1")).toHaveAttribute("aria-current", "page");
    await expectPagerFlushWhileScrolling(page, nav);
    await page.locator(".app-content").evaluate((el) => el.scrollTo(0, el.scrollHeight));

    const lastRowBottom = await page
      .getByRole("row")
      .last()
      .evaluate((el) => el.getBoundingClientRect().bottom);

    const pagerTop = await nav.evaluate((el) => el.getBoundingClientRect().top);

    expect(lastRowBottom).toBeLessThanOrEqual(pagerTop + 1);
    await page.evaluate(() => document.fonts.ready);

    const surface = await page.locator(".history-table-surface").boundingBox();
    const nextBox = await next.boundingBox();

    expect(surface && nextBox && Math.abs(surface.x + surface.width - nextBox.x - nextBox.width)).toBeLessThanOrEqual(
      1,
    );
    expect(await nav.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    await page.screenshot({ path: testInfo.outputPath(`audit-pagination-${width}.png`) });

    await next.focus();
    await page.keyboard.press("Enter");
    await expect(nav.getByText("Page 2")).toBeVisible();
    await expect(page.getByRole("region", { name: "Action history results" })).toBeFocused();
    await expect(nav.getByRole("button", { name: "Next page" })).toBeDisabled();
    await expect(nav.getByRole("link", { name: "Previous page" })).toHaveAttribute("href", /repository=.*&revision=/);

    const rows = page.getByRole("table", { name: "Audit log" }).getByRole("row");
    const opener = rows.last().getByRole("button");
    const origin = page.url();

    await rows.last().getByRole("cell").last().click();
    await expect(page.locator(".history-table tr.is-selected")).toHaveCount(1);
    await expect(page.locator(".history-table tr.is-selected button")).toHaveAttribute("id", "history-row-1");
    await page.getByRole("link", { name: "Open full screen" }).click();
    expect(new URL(page.url()).pathname).toBe("/audit-log/runs/op-repair-obs-1");
    await page.getByRole("button", { name: "Back to action history" }).click();
    await expect(page).toHaveURL(origin);
    await expect(opener).toBeFocused();
    await page.goBack();
    await expect(nav.getByText("Page 1")).toBeVisible();
  });
}

test("analytics lists page independently and classifier selection starts on the first page", async ({ page }) => {
  const [record] = analyticsDashboard.classification_history;

  const records = Array.from({ length: 52 }, (_, i) => ({
    ...record,
    id: String(i).padStart(2, "0"),
    classifier_id: i < 25 ? "alpha" : "beta",
    summary: `Assessment ${i}`,
  }));

  const jobs = Array.from({ length: 30 }, (_, i) => ({ ...failedJob, id: `job-${i}` }));

  await page.route("**/api/v1/dashboard", (route) =>
    route.fulfill({ json: { ...analyticsDashboard, classification_history: records, operations: jobs } }),
  );
  await page.goto("/analytics");

  const nav = page.getByRole("navigation", { name: "Classified failure pages" });
  const jobPages = page.getByRole("navigation", { name: "Failed classifier job pages" });

  await nav.getByRole("combobox").selectOption("3");
  await expect(page.getByRole("table").getByRole("row")).toHaveCount(3);
  await expect(page.getByText("Assessment 50", { exact: true })).toBeVisible();
  await expect(nav.getByRole("button", { name: "Next page" })).toBeDisabled();
  await jobPages.getByRole("button", { name: "Next page" }).click();
  await expect(page.getByRole("region", { name: "Failed classifier jobs" }).getByRole("listitem")).toHaveCount(5);
  await expect(nav.getByRole("combobox")).toHaveValue("3");
  await page.getByRole("button", { name: /Filter failures by alpha/ }).click();
  await expect(nav.getByRole("combobox")).toHaveValue("1");
  await expect(nav.getByRole("combobox")).toBeDisabled();
  await expect(nav.getByRole("button", { name: "Previous page" })).toBeDisabled();
  await expect(nav.getByRole("button", { name: "Next page" })).toBeDisabled();
});

test("operation pages preserve the selected row through expanded details and reset on a new status", async ({
  page,
}) => {
  const operations = Array.from({ length: 26 }, (_, index) => ({ ...failedJob, id: `failed-${index}` }));

  await page.route("**/api/v1/dashboard", (route) => route.fulfill({ json: { ...dashboard, operations } }));
  await page.goto("/workflows?view=failed");

  const nav = page.getByRole("navigation", { name: "Operation history pages" });

  await expectPagerFlushWhileScrolling(page, nav);
  await nav.getByRole("button", { name: "Next page" }).click();
  await expect(nav.getByRole("combobox")).toHaveValue("2");
  await expect(page.getByRole("table")).toBeFocused();
  await expect(page.getByRole("table").getByRole("row")).toHaveCount(2);
  await page.getByRole("button", { name: /Open details for/ }).click();
  await page.getByRole("link", { name: "Open full screen" }).click();
  await page.getByRole("button", { name: "Back to operation history" }).click();
  await expect(nav.getByRole("combobox")).toHaveValue("2");
  await page.getByRole("link", { name: "All", exact: true }).click();
  await expect(nav.getByRole("combobox")).toHaveValue("1");
  await page.getByRole("link", { name: "Completed", exact: true }).click();
  await expect(nav).toHaveCount(0);
});
