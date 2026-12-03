import { expect } from "@playwright/test";

import type { BranchMeasurement } from "@monitor/lib/dashboard-types";
import { emptyDashboard } from "@monitor/test-dashboard";

import { test } from "./browser";
import { actionEventPage, dashboard } from "./dashboard-fixture";

const measurement: BranchMeasurement = {
  measured_at: "2026-11-30T12:04:00Z",
  measure: {
    head_sha: "a".repeat(40),
    tree_bytes: 4 * 1024 ** 2,
    dashboard_bytes: 6 * 1024 ** 2,
    reachable_history_bytes: 260 * 1024 ** 2,
    weekly_growth_bytes: 2 * 1024 ** 2,
    file_count: 1234,
    commit_count: 5678,
    snapshot_fetch_ms: 187,
  },
  snapshot_over_limit: true,
  history_over_limit: true,
};

for (const width of [1440, 864, 768, 390]) {
  test(`current dashboard pages at ${width}px`, { tag: "@design" }, async ({ page }, testInfo) => {
    await page.clock.setFixedTime(new Date("2026-11-30T12:05:00Z"));
    await page.setViewportSize({ width, height: width === 390 ? 844 : 1000 });
    await page.route("**/api/v1/dashboard", (route) =>
      route.fulfill({ json: { ...dashboard, latest_measurement: measurement } }),
    );
    await page.route("**/api/v1/action-events?**", (route) => route.fulfill({ json: actionEventPage }));

    for (const [name, path, ready] of [
      ["dashboard", "/", page.getByRole("heading", { name: "Approve the desktop entry fix" })],
      [
        "operations",
        "/workflows",
        page.getByRole("button", { name: /Open details for Repair operation op-repair-obs-1/ }),
      ],
      ["analytics", "/analytics", page.getByText("snapcraft-missing-stage-package", { exact: true })],
      ["audit", "/audit-log", page.getByRole("row", { name: "Open run for Repair" })],
    ] as const) {
      await page.goto(path);
      await expect(ready).toBeVisible();
      await page.evaluate(() => document.fonts.ready);
      await page.screenshot({
        path: testInfo.outputPath(`${name}-${width}.png`),
        animations: "disabled",
        fullPage: true,
      });

      if (name === "dashboard") {
        const repair = page
          .getByRole("region", { name: "Repair status" })
          .getByRole("article")
          .filter({ hasText: "obs-studio" });

        await repair.evaluate((card) => card.scrollIntoView({ block: "center" }));
        await repair.screenshot({ path: testInfo.outputPath(`repair-card-${width}.png`), animations: "disabled" });

        for (const heading of ["Failed GitHub workflows", "Disabled workflows"]) {
          const section = page.getByRole("region", { name: heading });

          await section.screenshot({ path: testInfo.outputPath(`${heading}-${width}.png`), animations: "disabled" });
        }
      }
    }

    await page.route("**/api/v1/dashboard", (route) => route.fulfill({ json: emptyDashboard }));
    await page.goto("/");
    await expect(page.getByText("No decisions pending.")).toBeVisible();
    await page.screenshot({ path: testInfo.outputPath(`quiet-${width}.png`), animations: "disabled", fullPage: true });
  });
}

for (const width of [1440, 864, 390]) {
  test(`inspect a worker failure before retrying at ${width}px`, { tag: "@design" }, async ({ page }, testInfo) => {
    const reason = "worker step outcome failure: operation envelope is empty";

    const repair = {
      id: "op-repair-worker-error",
      kind: "repair",
      status: "failed",
      outcome: "worker-error",
      reason,
      label: "Worker error · 0 of 3 attempts",
      subject: { repository: "snapcrafters/webkitgtk-sdk" },
      owner: {
        ref: "refs/heads/gha",
        run: { repository: "clwsgruk/snapforge", workflow: "monitor.yaml", run_id: 42, run_attempt: 1 },
      },
      created_at: emptyDashboard.collected_at,
      updated_at: emptyDashboard.collected_at,
      operator_retry_allowed: true,
      budget: { used_iterations: 0, max_iterations: 3 },
      phases: [],
    };

    await page.setViewportSize({ width, height: 1000 });
    await page.route("**/api/v1/dashboard", (route) =>
      route.fulfill({
        json: {
          ...emptyDashboard,
          operations: [repair],
          allowed_controls: [{ action: "retry", subject_id: repair.id, enabled: true }],
        },
      }),
    );
    await page.goto("/");

    const card = page.getByRole("region", { name: "Pending decisions" }).getByRole("article");

    await card.getByRole("button", { name: /Repair worker failed/ }).click();

    const inspect = card.getByRole("link", { name: "View repair details" });
    const runLink = card.getByRole("link", { name: /Open repair workflow run/ });
    const retry = card.getByRole("button", { name: "Retry repair", exact: true });

    await expect(card.getByText(/No repair attempts were recorded/)).toBeVisible();
    await expect(card.getByText("A retry starts a new repair with up to 3 attempts.")).toBeVisible();
    await expect(retry).toBeEnabled();
    await expect(runLink).toHaveAttribute("href", "https://github.com/clwsgruk/snapforge/actions/runs/42/attempts/1");
    await page.evaluate(() => document.fonts.ready);

    const links = await runLink.boundingBox();
    const button = await retry.boundingBox();

    expect(button && links && button.y - (links.y + links.height)).toBeGreaterThanOrEqual(12);
    expect(await card.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    await card.screenshot({ path: testInfo.outputPath(`worker-failure-${width}.png`), animations: "disabled" });
    await inspect.click();

    const flyout = page.getByRole("dialog", { name: "Repair operation" });

    await expect(flyout.getByText(/No repair attempts were recorded/)).toBeVisible();
    await flyout.getByText("Recorded diagnostic").click();
    await expect(flyout.getByText(reason)).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(inspect).toBeFocused();
  });
}
