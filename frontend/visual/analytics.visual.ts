import { expect } from "@playwright/test";

import { analyticsDashboard, failedJob } from "./analytics-fixture";
import { test } from "./browser";

test("filter classifier activity and follow the target and classifier failures", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.route("**/api/v1/dashboard", (route) =>
    route.fulfill({ json: { ...analyticsDashboard, operations: [failedJob] } }),
  );
  await page.goto("/analytics");

  const chart = page.getByRole("button", { name: "Filter failures by snapcraft-missing-stage-package, 2 assessments" });

  await expect(chart).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollHeight)).toBe(844);
  await chart.focus();
  await page.keyboard.press("Enter");
  await expect(chart).toHaveAttribute("aria-pressed", "true");

  const failures = page.getByRole("region", { name: "Classified failures" });

  await expect(failures.getByRole("row")).toHaveCount(3);

  const attempts = failures.getByRole("link");

  await expect(attempts.nth(0)).toHaveAttribute(
    "href",
    "https://github.com/snapcrafters/audacity/actions/runs/555001/attempts/2",
  );
  await expect(attempts.nth(1)).toHaveAttribute(
    "href",
    "https://github.com/snapcrafters/audacity/actions/runs/555001/attempts/1",
  );
  expect(await failures.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
  await failures.getByRole("button", { name: "Show all classifiers" }).click();
  await expect(failures.getByRole("row")).toHaveCount(5);

  const jobs = page.getByRole("region", { name: "Failed classifier jobs" });

  await expect(jobs.getByRole("link", { name: /Open classifier run/ })).toHaveAttribute(
    "href",
    "https://github.com/clwsgruk/snapforge/actions/runs/7733/attempts/2",
  );
  await jobs.getByRole("link", { name: /Operation details/ }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page).toHaveURL("/workflows?view=failed");
  await expect(page.getByRole("dialog")).toHaveCount(0);
});
