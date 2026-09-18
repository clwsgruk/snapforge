import { expect, test } from "@playwright/test";

import { analyticsDetail, analyticsOverview, analyticsPage } from "./analytics-fixture";
import { dashboard } from "./dashboard-fixture";

test.beforeEach(async ({ page }) => {
  await page.clock.setFixedTime(new Date("2026-09-18T09:12:00Z"));
});

for (const width of [1440, 864, 768, 390]) {
  test(`classifier analytics and evidence at ${width}px`, async ({ page }) => {
    const errors: string[] = [];

    page.on("pageerror", (error) => errors.push(error.message));
    page.on("console", (message) => {
      if (message.type() === "error") errors.push(message.text());
    });
    page.on("response", (response) => {
      if (response.status() >= 400 && response.url().includes("/icons/")) errors.push(response.url());
    });
    await page.route("**/api/v1/dashboard", (route) => route.fulfill({ json: dashboard }));
    await page.route("**/api/v1/analytics/classifiers?**", (route) => route.fulfill({ json: analyticsOverview }));
    await page.route("**/api/v1/analytics/matches?**", (route) => {
      expect(new URL(route.request().url()).searchParams.get("as_of")).toBe("42");

      return route.fulfill({ json: analyticsPage });
    });
    await page.route("**/api/v1/analytics/matches/1", (route) => route.fulfill({ json: analyticsDetail }));
    await page.setViewportSize({ width, height: 1000 });
    await page.goto("/analytics");
    await expect(page.getByRole("heading", { name: "Classifier history" })).toBeVisible();
    await expect(page.getByText("99", { exact: true })).toBeVisible();
    await page.getByRole("combobox", { name: "Repository", exact: true }).selectOption("snapcrafters/audacity");
    await expect(page).toHaveURL(/repository=snapcrafters%2Faudacity/);
    await page.getByRole("combobox", { name: "Disposition", exact: true }).selectOption("transient");
    await expect(page).toHaveURL(/disposition=transient/);
    await expect(page.getByText("Advanced filters", { exact: true })).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Transient failures", exact: true })).toHaveCount(0);
    await expect(page.locator(".analytics-coverage")).toHaveCount(0);

    const failures = page.locator(".analytics-table");

    await expect(failures.getByRole("columnheader")).toHaveText([
      "Repository / job",
      "Classifier",
      "Evidence",
      "Failure (UTC)",
    ]);
    await expect(
      failures.getByRole("link", { name: /Open failed job for snapcrafters\/audacity:/ }).first(),
    ).toHaveAttribute("href", analyticsDetail.evaluation.attempt.job_url);
    await expect(failures.getByRole("link", { name: /View failure/ })).toHaveCount(0);
    await page.evaluate(() => document.fonts.ready);
    await page.screenshot({
      path: `test-results/analytics-overview-${width}.png`,
      fullPage: false,
      animations: "disabled",
    });
    await page.getByRole("heading", { name: "Matching failures", exact: true }).scrollIntoViewIfNeeded();
    await page.screenshot({
      path: `test-results/analytics-failures-${width}.png`,
      fullPage: false,
      animations: "disabled",
    });
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);

    if (width <= 768) {
      const cellWidth = await failures
        .locator("tbody td")
        .first()
        .evaluate((element) => element.getBoundingClientRect().width);

      const tableWidth = await failures.evaluate((element) => element.getBoundingClientRect().width);

      expect(cellWidth).toBeGreaterThan(tableWidth * 0.9);
    }

    const trigger = page.locator(".analytics-table").getByRole("button", { name: "external-transport" });

    await trigger.click();

    const drawer = page.getByRole("dialog", { name: "external-transport" });

    await expect(drawer).toBeVisible();
    await expect(drawer.getByRole("heading", { name: "external-transport", exact: true })).toBeFocused();
    await drawer.getByText("Assessment details", { exact: true }).click();
    await expect(drawer.getByText(analyticsDetail.evaluation.attempt.head_sha, { exact: true })).toBeVisible();
    await drawer.getByText("Assessment details", { exact: true }).click();
    await drawer.getByText("Evidence provenance", { exact: true }).click();
    await expect(drawer.locator(".analytics-provenance code")).toHaveText(analyticsDetail.evaluation.digest);
    await drawer.getByText("Evidence provenance", { exact: true }).click();
    await expect(drawer.getByRole("link", { name: "View failed job" })).toHaveAttribute(
      "href",
      analyticsDetail.evaluation.attempt.job_url,
    );
    await drawer.getByText("Expanded classifier input", { exact: true }).click();
    await expect(drawer.getByText("… gap in retained input …", { exact: true })).toBeVisible();
    await expect(drawer.getByText("<script>alert('untrusted log')</script>", { exact: true })).toBeVisible();
    await expect(page.locator(".analytics-input-line.is-matching")).toHaveCount(1);
    await page.evaluate(() => document.fonts.ready);

    const evidenceWidth = await drawer
      .locator(".analytics-evidence")
      .first()
      .evaluate((element) => {
        const range = document.createRange();

        range.selectNodeContents(element);

        return range.getBoundingClientRect().width;
      });

    expect(evidenceWidth).toBeGreaterThan(100);
    await page.screenshot({
      path: `test-results/analytics-evidence-${width}.png`,
      fullPage: false,
      animations: "disabled",
    });
    await drawer.getByText("Evaluation history (1)", { exact: true }).scrollIntoViewIfNeeded();
    await expect(drawer.getByRole("button", { name: "Close matching evidence", exact: true })).toBeVisible();
    expect(await drawer.evaluate((element) => element.scrollTop)).toBe(0);
    expect(await drawer.locator(".analytics-drawer-content").evaluate((element) => element.scrollTop)).toBeGreaterThan(
      0,
    );
    await page.keyboard.press("Escape");
    await expect(drawer).toHaveCount(0);
    await expect(trigger).toBeFocused();
    await page.goBack();
    await expect(page.getByRole("dialog")).toBeVisible();
    await page.keyboard.press("Escape");
    expect(errors).toEqual([]);
  });
}

test("analytics preserves stale data and explains empty or expired evidence", async ({ page }) => {
  let failed = false;
  let empty = false;

  await page.route("**/api/v1/dashboard", (route) => route.fulfill({ json: dashboard }));
  await page.route("**/api/v1/analytics/classifiers?**", (route) => {
    if (failed) return route.fulfill({ status: 503, json: { error: "Collection is temporarily unavailable." } });

    return route.fulfill({ json: analyticsOverview });
  });
  await page.route("**/api/v1/analytics/matches?**", (route) =>
    route.fulfill({ json: empty ? { ...analyticsPage, items: [] } : analyticsPage }),
  );
  await page.route("**/api/v1/analytics/matches/1", (route) =>
    route.fulfill({
      json: { ...analyticsDetail, evaluation: { ...analyticsDetail.evaluation, input: null, input_expired: true } },
    }),
  );
  await page.goto("/analytics");
  await expect(page.getByText("99", { exact: true })).toBeVisible();
  failed = true;
  await page.getByRole("button", { name: "Refresh", exact: true }).click();
  await expect(page.getByRole("alert")).toContainText("Showing the previous result");
  await expect(page.locator(".analytics-table").getByRole("button", { name: "external-transport" })).toBeVisible();
  await page.locator(".analytics-table").getByRole("button", { name: "external-transport" }).click();
  await expect(page.getByRole("dialog").getByRole("status")).toContainText("Expanded input has expired");
  await page.keyboard.press("Escape");
  failed = false;
  empty = true;
  await page.getByRole("button", { name: "Refresh", exact: true }).click();
  await expect(page.getByRole("cell", { name: /No classifier matches/ })).toBeVisible();
});

for (const width of [1440, 390]) {
  test(`incomplete matching evidence at ${width}px`, async ({ page }) => {
    await page.route("**/api/v1/dashboard", (route) => route.fulfill({ json: dashboard }));
    await page.route("**/api/v1/analytics/classifiers?**", (route) => route.fulfill({ json: analyticsOverview }));
    await page.route("**/api/v1/analytics/matches?**", (route) => route.fulfill({ json: analyticsPage }));
    await page.route("**/api/v1/analytics/matches/1", (route) =>
      route.fulfill({
        json: {
          ...analyticsDetail,
          evaluation: { ...analyticsDetail.evaluation, complete: false, incomplete_reasons: ["omitted-diagnostics"] },
        },
      }),
    );
    await page.setViewportSize({ width, height: 1000 });
    await page.goto("/analytics?match=1");

    const drawer = page.getByRole("dialog", { name: "external-transport" });

    await expect(
      drawer.getByText("Incomplete evidence: omitted-diagnostics. The match remains counted."),
    ).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    await page.screenshot({ path: `test-results/analytics-incomplete-${width}.png`, animations: "disabled" });
    await drawer.getByRole("button", { name: "Close matching evidence" }).click();
    await expect(drawer).toHaveCount(0);
    await expect(page).not.toHaveURL(/match=/);
  });
}
