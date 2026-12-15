import { expect, type Locator, type Page } from "@playwright/test";

import { analyticsDashboard, failedJob } from "./analytics-fixture";
import { test } from "./browser";
import { actionEventPage, dashboard } from "./dashboard-fixture";
import { scrollHistoryList } from "./history-detail-journey";

const expectPagerFlushWhileScrolling = async (page: Page, pager: Locator): Promise<void> => {
  await expect(pager).toBeVisible();

  const content = page.locator("#dashboard-content");

  await scrollHistoryList(page);

  const edge = await content.evaluate((el) => el.getBoundingClientRect().bottom);

  expect(
    await pager.evaluate((el, bottom) => {
      const { left, width } = el.getBoundingClientRect();

      return el.contains(document.elementFromPoint(left + width / 2, bottom - 1));
    }, edge),
  ).toBe(true);
};

const auditEvent = actionEventPage.events[0];
const repository = auditEvent.repository ?? "";
const revision = "a".repeat(40);

async function openAuditPages(page: Page): Promise<Locator> {
  const events = Array.from({ length: 27 }, (_, index) => ({ ...auditEvent, id: `evt-${index + 1}` }));

  await page.clock.setFixedTime(new Date("2026-11-30T12:05:00Z"));
  await page.route("**/api/v1/dashboard?**", (route) => route.fulfill({ json: { ...dashboard, data_sha: revision } }));
  await page.route("**/api/v1/action-events?**", (route) => {
    const last = new URL(route.request().url()).searchParams.get("page") === "2";

    return route.fulfill({
      json: {
        ...actionEventPage,
        events: last ? events.slice(25) : events.slice(0, 25),
        page: last ? 2 : 1,
        has_previous: last,
        has_next: !last,
      },
    });
  });
  await page.goto(`/audit-log?repository=${encodeURIComponent(repository)}&revision=${revision}`);

  return page.getByRole("navigation", { name: "Action history pages" });
}

test("audit pages keep the event distinct from its operation and preserve the filtered index", async ({ page }) => {
  const requests: URLSearchParams[] = [];

  page.on("request", (request) => {
    const { pathname, searchParams } = new URL(request.url());

    if (pathname === "/api/v1/action-events") requests.push(searchParams);
  });

  const nav = await openAuditPages(page);

  await expect(nav.getByRole("button", { name: "Previous page" })).toBeDisabled();
  await expect(nav.getByText("Page 1")).toHaveAttribute("aria-current", "page");

  // Dev StrictMode replays the initial mount. A page change and its details need one further read.
  const initialReads = requests.length;

  await nav.getByRole("link", { name: "Next page" }).press("Enter");
  await expect(nav.getByText("Page 2")).toBeVisible();
  await expect(page.getByRole("region", { name: "Action history results" })).toBeFocused();
  await expect(nav.getByRole("button", { name: "Next page" })).toBeDisabled();

  const row = page.getByRole("table", { name: "Audit log" }).getByRole("row").last();
  const opener = row.getByRole("button", { name: /evt-27$/ });
  const origin = page.url();

  await page.context().route("https://github.com/**", (route) => route.fulfill({ body: "Recorded effect" }));

  const popup = page.waitForEvent("popup");

  await row.getByRole("link", { name: /View staged candidate/ }).click();

  const effect = await popup;

  await expect(effect).toHaveURL(auditEvent.external_url ?? "");
  await effect.close();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page).toHaveURL(origin);

  await row.getByRole("cell").last().click();
  await expect(page.getByRole("dialog")).toContainText("evt-27");
  await expect(page.locator(".history-table tr.is-selected")).toHaveCount(1);
  await expect(page.locator(".history-table tr.is-selected button")).toHaveAttribute("id", "history-row-evt-27");
  await page.getByRole("link", { name: "Open full screen" }).click();

  const expanded = new URL(page.url());

  expect(expanded.pathname).toBe(`/audit-log/runs/${auditEvent.execution_id}`);
  expect(Object.fromEntries(expanded.searchParams)).toEqual({ event: "evt-27", page: "2", repository, revision });
  await page.getByRole("button", { name: "Back to action history" }).click();
  await expect(page).toHaveURL(origin);
  await expect(opener).toBeFocused();
  expect(requests).toHaveLength(initialReads + 1);
  expect(Object.fromEntries(requests[initialReads])).toEqual({ page: "2", page_size: "25", repository, revision });
  await page.goBack();
  await expect(nav.getByText("Page 1")).toBeVisible();
});

test("closing a linked operation returns to the same audit event and scroll position", async ({ page }) => {
  await openAuditPages(page);

  const opener = page.getByRole("button", { name: /evt-13$/ });
  const content = page.locator("#dashboard-content");

  await opener.focus();
  await scrollHistoryList(page);

  const scrollTop = await content.evaluate((element) => element.scrollTop);
  const origin = page.url();

  await page.keyboard.press("Enter");
  await page.getByRole("dialog").locator("summary").click();
  await page.getByRole("link", { name: "View owning operation" }).click();
  await page.getByRole("dialog", { name: "Repair operation" }).getByRole("link", { name: "Open full screen" }).click();
  await page.getByRole("button", { name: "Back to action history" }).click();
  await expect(page).toHaveURL(origin);
  await expect(opener).toBeFocused();
  await expect(content).toHaveJSProperty("scrollTop", scrollTop);
});

for (const width of [1440, 864, 390]) {
  test(`audit pagination aligns with the table at ${width}px`, { tag: "@design" }, async ({ page }, testInfo) => {
    await page.setViewportSize({ width, height: 800 });

    const nav = await openAuditPages(page);
    const next = nav.getByRole("link", { name: "Next page" });

    await expectPagerFlushWhileScrolling(page, nav);
    await page.locator("#dashboard-content").evaluate((el) => el.scrollTo(0, el.scrollHeight));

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
