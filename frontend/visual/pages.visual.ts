import { expect, type Locator, type Page } from "@playwright/test";

import type { Dashboard, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { emptyDashboard } from "@monitor/test-dashboard";

import { analyticsDashboard } from "./analytics-fixture";
import { test } from "./browser";
import { actionEventPage, dashboard } from "./dashboard-fixture";
import { captureHistoryRow, reviewHistoryRow } from "./history-detail-journey";

for (const [name, path] of [
  ["Operations", "/workflows"],
  ["Audit log", "/audit-log"],
]) {
  test(`keyboard navigation through ${name} details`, async ({ page }) => {
    await page.route("**/api/v1/dashboard", (route) => route.fulfill({ json: dashboard }));
    await page.route("**/api/v1/action-events?**", (route) => route.fulfill({ json: actionEventPage }));
    await page.goto(path);

    const table = page.getByRole("table", { name });

    await reviewHistoryRow(page, table, table.getByRole("button").first());
  });
}

test("switching features from the collapsed sidebar resets the content scroll", async ({ page }) => {
  await page.setViewportSize({ width: 1050, height: 480 });
  await page.route("**/api/v1/dashboard", (route) => route.fulfill({ json: dashboard }));
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Approve the desktop entry fix" })).toBeVisible();
  await page.keyboard.press("Control+b");
  await expect(page.getByRole("button", { name: "Expand navigation" })).toBeVisible();

  const content = page.locator("#dashboard-content");

  await content.evaluate((element) => {
    element.scrollTop = 200;
  });
  await expect(content).toHaveJSProperty("scrollTop", 200);
  await page.getByRole("link", { name: "Operations", exact: true }).click();
  await expect(page.getByRole("table", { name: "Operations" })).toBeVisible();
  await expect(content).toHaveJSProperty("scrollTop", 0);
});

for (const width of [1440, 864, 768, 390]) {
  test(`current dashboard pages at ${width}px`, { tag: "@design" }, async ({ page }, testInfo) => {
    await page.clock.setFixedTime(new Date("2026-11-30T12:05:00Z"));
    await page.setViewportSize({ width, height: width === 390 ? 844 : 1000 });
    await page.route("**/api/v1/dashboard", (route) =>
      route.fulfill({ json: new URL(page.url()).pathname === "/analytics" ? analyticsDashboard : dashboard }),
    );
    await page.route("**/api/v1/action-events?**", (route) => route.fulfill({ json: actionEventPage }));

    for (const [name, path, ready] of [
      ["dashboard", "/", page.getByRole("heading", { name: "Approve the desktop entry fix" })],
      [
        "operations",
        "/workflows",
        page.getByRole("button", { name: /Open details for Repair operation op-repair-obs-1/ }),
      ],
      ["analytics", "/analytics", page.getByRole("table", { name: "Classified failures" })],
      ["audit", "/audit-log", page.getByRole("row", { name: "Open audit event for Pushed branch" })],
    ] as const) {
      await page.goto(path);
      await expect(ready).toBeVisible();
      await page.evaluate(() => document.fonts.ready);
      await page.screenshot({
        path: testInfo.outputPath(`${name}-${width}.png`),
        animations: "disabled",
        fullPage: true,
      });

      if (name === "operations" || name === "audit") {
        const table = page.getByRole("table").first();
        const toggle = page.getByRole("button", { name: "Filters", exact: true });

        await toggle.press("Enter");
        await expect(page.getByRole("group", { name: "Filters" })).toBeVisible();
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
        await page.screenshot({ path: testInfo.outputPath(`${name}-filters-${width}.png`), animations: "disabled" });
        await toggle.press("Space");

        await captureHistoryRow(page, table.getByRole("button").first(), testInfo, name);

        if (name === "audit") {
          await page.locator("summary").filter({ hasText: "Repair operation" }).click();
          await page.getByRole("link", { name: "View owning operation" }).click();
          await expect(page.getByRole("dialog", { name: "Repair operation" })).toBeVisible();
          await page.screenshot({ path: testInfo.outputPath(`audit-owner-${width}.png`), animations: "disabled" });
        }
      }

      if (name === "analytics") {
        const failures = page.getByRole("region", { name: "Classified failures" });

        await failures.screenshot({
          path: testInfo.outputPath(`classified-failures-${width}.png`),
          animations: "disabled",
        });
      }

      if (name === "dashboard") {
        const repair = page
          .getByRole("region", { name: "Pending decisions" })
          .getByRole("article")
          .filter({ hasText: "obs-studio" });

        await repair.getByRole("button", { name: /Approve the desktop entry fix/ }).click();
        await expect(page.getByRole("region", { name: "Repair status" })).toHaveCount(0);
        expect(await repair.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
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
    await expect(page.getByText("All dashboard sections are empty.")).toBeVisible();
    await page.screenshot({ path: testInfo.outputPath(`quiet-${width}.png`), animations: "disabled", fullPage: true });
    await page.route("**/api/v1/actions", (route) =>
      route.fulfill({
        status: 202,
        json: { ...route.request().postDataJSON(), state: "submitted", submitted_at: emptyDashboard.collected_at },
      }),
    );
    await page.getByRole("button", { name: "Run monitor" }).click();

    const notice = page.getByRole("status").filter({ hasText: "Monitor requested" });

    await expect(notice).toBeVisible();
    await page.screenshot({ path: testInfo.outputPath(`monitor-toast-${width}.png`), animations: "disabled" });
  });
}

const reason = "worker step outcome failure: operation envelope is empty";

const repair: SnapshotOperation = {
  id: "op-repair-worker-error",
  kind: "repair",
  status: "failed",
  outcome: "worker-error",
  reason,
  label: "Worker error · 0 of 3 attempts",
  subject: { repository: "snapcrafters/webkitgtk-sdk" },
  owner: {
    ref: "refs/heads/main",
    run: { repository: "clwsgruk/snapforge", workflow: "monitor.yaml", run_id: 42, run_attempt: 1 },
  },
  created_at: emptyDashboard.collected_at,
  updated_at: emptyDashboard.collected_at,
  operator_retry_allowed: true,
  budget: { used_iterations: 0, max_iterations: 3 },
  phases: [],
};

const dismissal = (requestID: string): SnapshotOperation => ({
  id: `op-decision-${requestID}`,
  request_id: requestID,
  kind: "decision",
  status: "succeeded",
  outcome: "dismissed",
  intent: { action: "dismiss", subject_id: repair.id },
  label: "Dismissed",
  operator_retry_allowed: false,
  created_at: emptyDashboard.collected_at,
  updated_at: emptyDashboard.collected_at,
  phases: [],
});

async function openWorkerFailure(page: Page): Promise<Locator> {
  await page.clock.install({ time: new Date(emptyDashboard.collected_at) });
  await page.route("**/api/v1/dashboard", (route) =>
    route.fulfill({
      json: {
        ...emptyDashboard,
        operations: [repair],
        allowed_controls: ["retry", "dismiss"].map((action) => ({ action, subject_id: repair.id, enabled: true })),
      },
    }),
  );
  await page.goto("/");

  const card = page.getByRole("region", { name: "Pending decisions" }).getByRole("article");

  await card.getByRole("button", { name: /Repair worker failed/ }).click();

  return card;
}

test("inspect a worker diagnostic and dismiss the failed repair", async ({ page }) => {
  const card = await openWorkerFailure(page);

  const inspect = card.getByRole("link", { name: "View repair details" });
  const runLink = card.getByRole("link", { name: /Open repair workflow run/ });
  const retry = card.getByRole("button", { name: "Retry repair", exact: true });

  await expect(card.getByText(/No repair attempts were recorded/)).toBeVisible();
  await expect(card.getByText("A retry starts a new repair with up to 3 attempts.")).toBeVisible();
  await expect(retry).toBeEnabled();
  await expect(card.getByRole("button", { name: "Dismiss", exact: true })).toBeEnabled();
  await expect(runLink).toHaveAttribute("href", "https://github.com/clwsgruk/snapforge/actions/runs/42/attempts/1");
  await inspect.click();

  const flyout = page.getByRole("dialog", { name: "Repair operation" });

  await expect(flyout.getByText(/No repair attempts were recorded/)).toBeVisible();
  await flyout.getByRole("tab", { name: "Record" }).click();
  await flyout.getByText("Recorded diagnostic").click();
  await expect(flyout.getByText(reason)).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(inspect).toBeFocused();

  let requestID = "";

  await page.route("**/api/v1/actions", async (route) => {
    const request = route.request().postDataJSON();

    requestID = request.request_id;

    expect(request).toMatchObject({ action: "dismiss", subject_id: repair.id, expected_binding: "" });
    await route.fulfill({
      status: 202,
      json: { ...request, state: "submitted", submitted_at: emptyDashboard.collected_at },
    });
  });
  await card.getByRole("button", { name: "Dismiss", exact: true }).click();
  await expect(card.getByRole("status")).toContainText("Submitted · dismiss");
  await expect(card.getByRole("button", { name: "Retry repair", exact: true })).toBeDisabled();

  const status = page.getByRole("region", { name: "Repair status" });

  await expect(status).toHaveCount(0);

  await page.route("**/api/v1/dashboard", (route) =>
    route.fulfill({ json: { ...emptyDashboard, operations: [repair, dismissal(requestID)] } }),
  );
  await page.clock.fastForward(60_001);
  await expect(page.getByText("All dashboard sections are empty.")).toBeVisible();
  await expect(card).toHaveCount(0);
});

for (const width of [1440, 864, 390]) {
  test(`inspect a worker failure before retrying at ${width}px`, { tag: "@design" }, async ({ page }, testInfo) => {
    await page.setViewportSize({ width, height: 1000 });

    const card = await openWorkerFailure(page);
    const runLink = card.getByRole("link", { name: /Open repair workflow run/ });
    const retry = card.getByRole("button", { name: "Retry repair", exact: true });

    await page.evaluate(() => document.fonts.ready);

    const links = await runLink.boundingBox();
    const button = await retry.boundingBox();

    expect(button && links && button.y - (links.y + links.height)).toBeGreaterThanOrEqual(12);
    expect(await card.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    await card.screenshot({ path: testInfo.outputPath(`worker-failure-${width}.png`), animations: "disabled" });
    await page.route("**/api/v1/dashboard", (route) =>
      route.fulfill({ json: { ...emptyDashboard, operations: [repair, dismissal("req-dismiss")] } }),
    );
    await page.clock.fastForward(60_001);
    await page.getByText("Empty sections", { exact: true }).click();

    const empty = page.getByRole("list").filter({ hasText: "Repair status" });

    await empty.screenshot({ path: testInfo.outputPath(`dismissed-repair-${width}.png`), animations: "disabled" });
  });
}

for (const width of [1440, 864, 390]) {
  test(`a revision has a single card at ${width}px`, { tag: "@design" }, async ({ page }, info) => {
    await page.setViewportSize({ width, height: 1000 });
    await page.clock.setFixedTime(new Date(dashboard.collected_at));

    const { action, child, url } = await routeRevision(page);

    await page.goto(`/?action=${action.id}`);

    const card = page.getByRole("article");

    await expect(card).toHaveCount(1);
    await expect(card.getByRole("link", { name: /View staged diff/ })).toHaveAttribute("href", url);
    await expect(card.getByRole("link", { name: /Open pending workflow run/ })).toHaveAttribute(
      "href",
      /17011\/attempts\/1$/,
    );
    expect(await card.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    await page.evaluate(() => document.fonts.ready);
    await card.screenshot({ path: info.outputPath(`repair-revision-${width}.png`), animations: "disabled" });

    const opener = card.getByRole("link", { name: "View pending repair" });

    await opener.press("Enter");
    await expect(page.getByRole("dialog")).toContainText(child.id);
    await page.keyboard.press("Escape");
    await expect(opener).toBeFocused();
  });
}

async function routeRevision(
  page: Page,
): Promise<{ action: Dashboard["pending_actions"][number]; child: SnapshotOperation; url: string }> {
  const action = dashboard.pending_actions[0];
  const parent = dashboard.operations.find((op) => op.id === action.operation_id);
  const review = action.review;

  if (!parent || !review) throw new Error("Missing staged repair");

  const url = `https://github.com/${review.staging_repository}/compare/${review.base_sha}...${review.staging_commit_sha}`;
  const requestID = "req-revision";

  const child: SnapshotOperation = {
    kind: "repair",
    id: "op-revision",
    label: "Pending",
    status: "pending",
    request_id: requestID,
    created_at: dashboard.collected_at,
    updated_at: dashboard.collected_at,
    operator_retry_allowed: false,
    phases: [],
    subject: parent.subject,
    lineage: { parent_operation_id: parent.id },
    owner: {
      ref: "refs/heads/main",
      run: { repository: "clwsgruk/snapforge", workflow: "repair.yaml", run_id: 17011, run_attempt: 1 },
    },
  };

  await page.route("**/api/v1/dashboard", (route) =>
    route.fulfill({
      json: {
        ...emptyDashboard,
        pending_actions: [{ ...action, state: "revision-requested", request_id: requestID }],
        operations: [
          child,
          {
            kind: "decision",
            id: "op-decision",
            label: "Revision requested",
            phases: [],
            created_at: dashboard.collected_at,
            updated_at: dashboard.collected_at,
            operator_retry_allowed: false,
            outcome: "revision-requested",
            status: "succeeded",
            request_id: requestID,
          },
          {
            ...parent,
            receipts: [
              { effect: "staging", repository: review.staging_repository, url, recorded_at: parent.updated_at },
            ],
          },
        ],
      },
    }),
  );

  return { action, child, url };
}
