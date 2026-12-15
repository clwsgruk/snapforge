import { expect } from "@playwright/test";

import { test } from "./browser";
import { dashboard } from "./dashboard-fixture";

test.beforeEach(async ({ page }) => {
  await page.clock.setFixedTime(new Date("2026-11-30T12:05:00Z"));
  await page.route("**/api/v1/dashboard", (route) => route.fulfill({ json: dashboard }));
});

test("the sidebar shows plain links when there are decisions and failed operations", async ({ page }) => {
  await page.goto("/");

  const navigation = page.locator(".monitor-navigation");

  await expect(navigation.getByRole("link", { name: "Dashboard", exact: true })).toHaveText("Dashboard");
  await expect(navigation.getByRole("link", { name: "Operations", exact: true })).toHaveText("Operations");
});

test("all five overview tables align their columns and status indicators", async ({ page }) => {
  await page.route("**/api/v1/dashboard", (route) =>
    route.fulfill({
      json: {
        ...dashboard,
        allowed_controls: dashboard.allowed_controls.filter((control) => control.action !== "retry"),
        requested_reruns: [
          {
            id: 43,
            repo: "org/example",
            name: "Build",
            role: "build",
            run_attempt: 1,
            rerun_requested_at: dashboard.snapshot_generated_at,
          },
        ],
        pull_requests: [
          {
            number: 12,
            repo: "org/example",
            title: "Update snap",
            url: "https://github.com/org/example/pull/12",
            isDraft: true,
          },
        ],
      },
    }),
  );
  await page.goto("/");

  const tables = page.getByRole("table");
  const labels = ["Failure", "Disabled due to inactivity", "Open", "Rerun requested", "Draft"];

  await expect(page.getByRole("main").getByRole("heading", { level: 2 })).toHaveText([
    "Pending decisions",
    "Repair status",
    "Failed GitHub workflows",
    "Disabled workflows",
    "Testing issues",
    "GitHub workflow activity",
    "Open pull requests",
  ]);
  await expect(page.getByText("Empty sections", { exact: true })).toHaveCount(0);
  await expect(tables).toHaveCount(labels.length);
  await expect(page.getByRole("table", { name: "Open testing issues" })).toContainText("Comment recorded 34m ago");

  for (const [index, label] of labels.entries()) {
    const table = tables.nth(index);
    const status = table.getByRole("row").nth(1).getByRole("cell").last();

    await expect(table.getByRole("columnheader").last()).toHaveText("Status");
    await expect(status.locator(".status-indicator")).toHaveText(label);
  }

  for (const width of [1440, 864, 768, 390]) {
    await page.setViewportSize({ width, height: 1000 });

    const positions = await tables.evaluateAll((nodes) =>
      nodes.map((table) => ({
        columns: Array.from(table.querySelectorAll("tbody tr:first-child td"), (cell) => {
          const bounds = cell.getBoundingClientRect();

          return [bounds.left, bounds.right];
        }),
        statusStart: table.querySelector(".status-indicator")?.getBoundingClientRect().left,
      })),
    );

    expect(positions[0].columns).toHaveLength(4);

    for (const position of positions.slice(1)) expect(position).toEqual(positions[0]);
  }
});

test("the dashboard and repository failure table fit a narrow viewport", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/");
  await expect(page.getByRole("link", { name: "Open failed workflow for audacity" })).toBeVisible();
  await expect(page.locator("main footer")).toHaveCount(0);
  await page.evaluate(() => document.fonts.ready);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
  expect(await page.evaluate(() => document.documentElement.scrollHeight)).toBe(844);

  const table = page.getByRole("region", { name: "Failed GitHub workflows" }).getByRole("table");

  expect(
    await table.evaluate((node) => {
      const bounds = node.getBoundingClientRect();

      return bounds.left >= 0 && bounds.right <= window.innerWidth && node.scrollWidth <= node.clientWidth;
    }),
  ).toBe(true);
});

test("the brand tag stays flush with the top and aligned with the icons in both sidebar states", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto("/");

  const rail = page.locator(".monitor-navigation");
  const tag = rail.locator(".snapforge-tag");
  const icon = rail.getByRole("link", { name: /Dashboard/ }).locator("svg");

  for (const label of ["Collapse navigation", "Expand navigation"]) {
    const toggle = page.getByRole("button", { name: label });

    await expect(toggle).toBeVisible();
    await expect
      .poll(async () => {
        const [navBox, tagBox, iconBox] = await Promise.all([
          rail.boundingBox(),
          tag.boundingBox(),
          icon.boundingBox(),
        ]);

        if (!navBox || !tagBox || !iconBox) return null;

        return {
          topInset: tagBox.y - navBox.y,
          centerOffset: tagBox.x + tagBox.width / 2 - (iconBox.x + iconBox.width / 2),
        };
      })
      .toEqual({ topInset: 0, centerOffset: 0 });
    await toggle.click();
  }
});

test("the narrow navigation rail keeps its links accessible when collapsed", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/");

  const navigation = page.getByRole("navigation", { name: "Main navigation" });
  const analytics = navigation.getByRole("link", { name: "Analytics" });
  const expand = page.getByRole("button", { name: "Expand navigation" });
  const version = page.getByTitle(dashboard.application_version, { exact: true });

  await expect(expand).toHaveAttribute("aria-expanded", "false");
  await expect(version).toBeHidden();
  await analytics.focus();
  await page.keyboard.press("Enter");
  await expect(analytics).toHaveAttribute("aria-current", "page");
  await expect(page).toHaveURL(/\/analytics$/);
  await expand.click();

  const collapse = page.getByRole("button", { name: "Collapse navigation" });

  await expect(collapse).toHaveAttribute("aria-expanded", "true");
  await expect(version).toBeVisible();
  await expect(version).toHaveText(`Version: ${dashboard.application_version.slice(0, 8)}`);
  await expect.poll(() => version.evaluate((el) => el.clientWidth >= el.scrollWidth)).toBe(true);

  const labelBox = await version.boundingBox();
  const toggleBox = await collapse.boundingBox();

  expect(labelBox && toggleBox && labelBox.x + labelBox.width <= toggleBox.x).toBe(true);
  expect(
    labelBox && toggleBox && Math.abs(labelBox.y + labelBox.height / 2 - (toggleBox.y + toggleBox.height / 2)),
  ).toBeLessThan(1);
  await collapse.press("Enter");
  await expect(version).toBeHidden();
  await expect(navigation.locator("[parenturl], [depth]")).toHaveCount(0);
});

test("a pending repair links to its owning workflow before any phases are published", async ({ page }) => {
  const pending = {
    id: "op-queued-repair",
    kind: "repair",
    label: "Pending",
    status: "pending",
    created_at: dashboard.collected_at,
    updated_at: dashboard.collected_at,
    operator_retry_allowed: false,
    subject: { repository: "snapcrafters/webkitgtk-sdk" },
    phases: [],
    owner: {
      ref: "refs/heads/main",
      run: { repository: "clwsgruk/snapforge", workflow: "monitor.yaml", run_id: 17009, run_attempt: 2 },
    },
  };

  await page.route("**/api/v1/dashboard", (route) => route.fulfill({ json: { ...dashboard, operations: [pending] } }));
  await page.goto("/");

  const card = page.getByRole("region", { name: "Repair status" });
  const run = "https://github.com/clwsgruk/snapforge/actions/runs/17009/attempts/2";

  await expect(card.getByRole("link", { name: /Open repair workflow run/ })).toHaveAttribute("href", run);

  const opener = card.getByRole("link", { name: "View repair details" });

  await opener.focus();
  await page.keyboard.press("Enter");

  const flyout = page.getByRole("dialog", { name: "Repair operation" });

  await expect(flyout.getByRole("link", { name: /Run #17009 · attempt 2/ })).toHaveAttribute("href", run);
  await page.keyboard.press("Escape");
  await expect(opener).toBeFocused();
});

test("a report link keeps the verified historical revision through navigation", async ({ page }) => {
  const revision = "b".repeat(40);
  const path = "/workflows/operations/op-repair-audacity-2";

  await page.route(`**/api/v1/dashboard?revision=${revision}`, (route) =>
    route.fulfill({ json: { ...dashboard, data_sha: revision, mutations_enabled: false, csrf_token: undefined } }),
  );
  await page.goto(`${path}?revision=${revision}`);

  const detail = page.getByRole("region", { name: "Repair operation" });

  await expect(detail).toBeVisible();
  await expect(page.getByText(revision.slice(0, 12))).toBeVisible();
  await expect(page.getByRole("button", { name: "Run monitor" })).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Open current dashboard" })).toHaveAttribute("href", path);
  await detail.getByRole("link", { name: "Collapse to fly-out" }).click();
  await expect(page.getByRole("dialog", { name: "Repair operation" })).toBeVisible();
  await expect(page).toHaveURL(new RegExp("revision=" + revision));
  await page.keyboard.press("Escape");
  await page.getByRole("navigation").getByRole("link", { name: "Analytics" }).click();
  await expect(page).toHaveURL(`/analytics?revision=${revision}`);
});
