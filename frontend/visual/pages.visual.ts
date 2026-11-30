import { expect, test, type Page } from "@playwright/test";

import { dashboard } from "./dashboard-fixture";
import { operationDashboard } from "./operations-fixture";

test.beforeEach(async ({ page }) => {
  await page.clock.setFixedTime(new Date("2026-09-18T09:12:00Z"));
});

// The shell scrolls content internally; capture the settled viewport.
const captureViewport = async (page: Page, path: string): Promise<void> => {
  await page.evaluate(() => document.fonts.ready);
  await page.screenshot({ path, fullPage: false, animations: "disabled" });
};

const browserErrors = new WeakMap<Page, string[]>();

test.beforeEach(({ page }) => {
  const errors: string[] = [];

  browserErrors.set(page, errors);
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("console", (message) => {
    if (message.type() === "error") errors.push(message.text());
  });
  page.on("response", (response) => {
    if (response.status() >= 400 && /\/(icons|assets)\//.test(response.url())) errors.push(response.url());
  });
});
test.afterEach(({ page }) => {
  expect(browserErrors.get(page)).toEqual([]);
});

const actionEventPage = {
  events: [
    {
      id: 4,
      occurred_at: "2026-09-03T14:30:00Z",
      action: "opened-pull-request",
      actor_type: "snapforge",
      actor_identity: "Snapforge",
      execution_id: "remediate:finding-discord:1",
      repository: "snapcrafters/discord",
      branch: "maintenance/finding-discord-1",
      commit_sha: "31e783beb15177f0",
      external_url: "https://github.com/snapcrafters/discord/pull/101",
      external_label: "View pull request",
    },
    {
      id: 3,
      occurred_at: "2026-09-03T14:28:00Z",
      action: "approved-remediation",
      actor_type: "operator",
      actor_identity: "jon@example.com",
      execution_id: "remediate:finding-discord:1",
      repository: "snapcrafters/discord",
    },
    {
      id: 2,
      occurred_at: "2026-09-03T14:24:00Z",
      action: "pushed-branch",
      actor_type: "snapforge",
      actor_identity: "Snapforge",
      execution_id: "remediate:finding-discord:1",
      repository: "snapcrafters/discord",
      branch: "maintenance/finding-discord-1",
      commit_sha: "31e783beb15177f0",
      external_url: "https://github.com/clwsgruk/discord/commit/31e783beb15177f0",
      external_label: "View commit",
    },
    {
      id: 1,
      occurred_at: "2026-09-03T13:12:00Z",
      action: "commented",
      actor_type: "snapforge",
      actor_identity: "Snapforge",
      execution_id: "finding:finding-code:1",
      repository: "snapcrafters/code",
      external_url: "https://github.com/snapcrafters/code/issues/42",
      external_label: "View on GitHub",
    },
  ],
  page: 1,
  page_size: 25,
  has_previous: false,
  has_next: false,
  facets: {
    repositories: ["snapcrafters/code", "snapcrafters/discord"],
    actions: ["approved-remediation", "commented", "opened-pull-request", "pushed-branch"],
    actors: ["Snapforge", "jon@example.com"],
  },
};

const configuration = {
  revision: 0,
  csrf_token: "visual",
  settings: [
    {
      key: "scheduler-enabled",
      section: "harness",
      label: "Scheduler Enabled",
      description: "Run repository discovery on the configured schedule.",
      type: "boolean",
      baseline: true,
      effective: true,
      editable: true,
    },
    {
      key: "maintenance-schedule",
      section: "harness",
      label: "Maintenance Schedule",
      description: "Cron schedule used for automatic repository discovery.",
      type: "string",
      baseline: "0 0 * * * *",
      effective: "0 0 * * * *",
      editable: true,
    },
    {
      key: "write-actions",
      section: "harness",
      label: "Write Actions",
      description: "Allow approved workflows to make external GitHub changes.",
      type: "boolean",
      baseline: false,
      override: true,
      effective: true,
      editable: true,
    },
    {
      key: "notification-user",
      section: "harness",
      label: "Notification User",
      description: "GitHub user used for participation-aware notifications.",
      type: "string",
      baseline: "jnsgruk",
      effective: "jnsgruk",
      editable: true,
    },
    {
      key: "validation-timeout",
      section: "harness",
      label: "Validation Timeout",
      description: "Maximum validation runtime in nanoseconds.",
      type: "duration",
      baseline: 7200000000000,
      effective: 7200000000000,
      editable: true,
    },
    {
      key: "agent-profile-1-name",
      section: "agent",
      label: "Agent Profile 1 Name",
      description: "Managed by the deployment and locked in the dashboard.",
      type: "string",
      baseline: "codex",
      effective: "codex",
      editable: false,
    },
    {
      key: "agent-profile-1-model",
      section: "agent",
      label: "Agent Profile 1 Model",
      description: "Model used by future agent runs.",
      type: "string",
      baseline: "gpt-5.6-codex",
      effective: "gpt-5.6-codex",
      editable: true,
    },
    {
      key: "agent-profile-1-memory",
      section: "agent",
      label: "Agent Profile 1 Memory",
      description: "Memory limit for future runs, for example 8g or 512m (minimum 6m).",
      type: "string",
      baseline: "4g",
      effective: "4g",
      editable: true,
    },
    {
      key: "runner-root",
      section: "agent",
      label: "Runner Root",
      description: "Managed by the deployment and locked in the dashboard.",
      type: "string",
      baseline: "runner",
      effective: "runner",
      editable: false,
    },
    {
      key: "agent-profile-1-cpus",
      section: "agent",
      label: "Agent Profile 1 CPUs",
      description: "CPU limit for future runs; fractional values are supported.",
      type: "string",
      baseline: "4",
      effective: "4",
      editable: true,
    },
    {
      key: "agent-profile-1-pids",
      section: "agent",
      label: "Agent Profile 1 PIDs",
      description: "Maximum processes in each future agent container.",
      type: "integer",
      baseline: 512,
      effective: 512,
      editable: true,
    },
    {
      key: "agent-profile-1-timeout",
      section: "agent",
      label: "Agent Profile 1 Timeout",
      description: "Maximum runtime for future agent attempts.",
      type: "duration",
      baseline: 2700000000000,
      effective: 2700000000000,
      editable: true,
    },
    {
      key: "tokenator-repository",
      section: "tokenator",
      label: "Tokenator Repository",
      description: "Repository containing the Snapcrafters inventory.",
      type: "string",
      baseline: "snapcrafters/tokenator",
      effective: "snapcrafters/tokenator",
      editable: true,
    },
    {
      key: "tokenator-path",
      section: "tokenator",
      label: "Tokenator Path",
      description: "Inventory path within the Tokenator repository.",
      type: "string",
      baseline: "tokenator.yaml",
      effective: "tokenator.yaml",
      editable: true,
    },
  ],
};

const captureAuditDesktop = async (page: Page): Promise<void> => {
  await page.goto("/audit-log");
  await expect(page.getByRole("heading", { name: "Action history" })).toBeVisible();
  await expect(page.getByRole("link", { name: /View pull request/ })).toHaveAttribute("target", "_blank");

  const actionBox = await page.getByRole("button", { name: "Open run for Opened pull request" }).boundingBox();
  const sourceBox = await page.getByRole("link", { name: /View pull request/ }).boundingBox();

  expect(actionBox).not.toBeNull();
  expect(sourceBox).not.toBeNull();
  expect(sourceBox?.y ?? 0).toBeGreaterThanOrEqual((actionBox?.y ?? 0) + (actionBox?.height ?? 0));
  await page.getByRole("row", { name: "Open run for Pushed branch" }).click();
  await expect(page.getByRole("dialog", { name: "Operation details" })).toBeVisible();
  await page.getByRole("button", { name: "Close operation details" }).click();
  await captureViewport(page, "test-results/audit-log-desktop.png");
};

const captureAuditMobile = async (page: Page): Promise<void> => {
  await page.goto("/audit-log");

  const filters = page.locator(".audit-filters");

  await expect(filters).toHaveCSS("display", "grid");
  await page.evaluate(() => document.fonts.ready);

  const columns = await filters.evaluate((element) => getComputedStyle(element).gridTemplateColumns);

  expect(columns.split(" ")).toHaveLength(1);
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);

  const table = page.locator(".audit-table-shell");

  await expect.poll(() => table.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
  await captureViewport(page, "test-results/audit-log-mobile.png");
  await page.goto("/configuration/harness");
  await page.getByRole("button", { name: "Edit Notification User", exact: true }).click();
  await page.getByRole("textbox", { name: "Notification User override" }).fill("snapforge-bot");
  await expect(page.getByRole("button", { name: "Save changes" })).toBeInViewport();
  await expect(page.getByRole("textbox", { name: "Notification User override" })).toBeInViewport();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
  await captureViewport(page, "test-results/configuration-mobile.png");
};

const captureWorkflowsIndexMobile = async (page: Page): Promise<void> => {
  await page.goto("/workflows?view=failed");

  await expect(page.locator(".operations-intro")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Operation history" })).toBeVisible();
  await expect(page.locator(".operation-table tbody").first()).toHaveCSS("display", "block");
  await page.evaluate(() => document.fonts.ready);
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
  await captureViewport(page, "test-results/workflows-index-mobile.png");
};

const captureConfigurationDesktop = async (page: Page): Promise<void> => {
  await page.goto("/configuration/harness");
  await page.getByRole("button", { name: "Edit Notification User", exact: true }).click();
  await page.getByRole("textbox", { name: "Notification User override" }).fill("snapforge-bot");
  await expect(page.getByText("1 unsaved change")).toBeVisible();

  const saveBar = await page.locator(".configuration-save-bar").boundingBox();
  const statusBar = await page.locator(".status-bar").boundingBox();

  expect(saveBar).not.toBeNull();
  expect(statusBar).not.toBeNull();
  expect(Math.abs(saveBar!.y + saveBar!.height - statusBar!.y)).toBeLessThanOrEqual(1);
  expect(await page.evaluate(() => document.documentElement.scrollHeight)).toBe(1000);
  await captureViewport(page, "test-results/configuration-edit-desktop.png");
  await page.goto("/configuration/agent");
  await expect(page.getByRole("heading", { name: "Agent runtime" })).toBeVisible();
  await captureViewport(page, "test-results/configuration-desktop.png");
  await page.getByRole("button", { name: "Edit Agent Profile 1 Model", exact: true }).click();
  await page.getByRole("textbox", { name: "Agent Profile 1 Model override" }).fill("new-model");
  await page.getByRole("button", { name: "Edit Agent Profile 1 CPUs", exact: true }).click();
  await page.getByRole("textbox", { name: "Agent Profile 1 CPUs override" }).fill("0.5");
  await expect(page.getByText("2 unsaved changes")).toBeVisible();
  await captureViewport(page, "test-results/configuration-agent-edit-desktop.png");
  await expectNavigationToggleCentered(page);
  await page.getByRole("button", { name: "Collapse navigation" }).click();
  await expectNavigationToggleCentered(page);
  await page.getByRole("button", { name: "Expand navigation" }).click();
};

const expectNavigationToggleCentered = async (page: Page): Promise<void> => {
  const toggle = page.locator(".monitor-navigation .collapse-toggle");
  const button = await toggle.boundingBox();
  const icon = await toggle.locator(".ds.icon").boundingBox();

  expect(button).not.toBeNull();
  expect(icon).not.toBeNull();
  expect(icon!.y - button!.y).toBeGreaterThanOrEqual(8);
  expect(Math.abs(icon!.y + icon!.height / 2 - button!.y - button!.height / 2)).toBeLessThanOrEqual(1);
};

const expectBrandTagBesideTitle = async (page: Page): Promise<void> => {
  const brandTag = page.locator('.monitor-navigation img[src="/branding/snapforge-tag.svg"]');

  await expect(brandTag).toBeVisible();

  const brandTagBox = await brandTag.boundingBox();
  const brandTitleBox = await page.locator(".monitor-navigation .side-navigation-header .title").boundingBox();

  expect(brandTagBox).not.toBeNull();
  expect(brandTitleBox).not.toBeNull();
  expect((brandTagBox?.x ?? 0) + (brandTagBox?.width ?? 0)).toBeLessThan(brandTitleBox?.x ?? 0);
};

const expectCollapsedBrandTagCentered = async (page: Page): Promise<void> => {
  const navigation = page.locator(".monitor-navigation");
  const brand = navigation.locator(".brand");

  await expect(brand).toBeVisible();

  const brandBox = await brand.boundingBox();
  const navigationBox = await navigation.boundingBox();

  expect(brandBox).not.toBeNull();
  expect(navigationBox).not.toBeNull();
  expect((brandBox?.x ?? 0) + (brandBox?.width ?? 0) / 2).toBe(
    (navigationBox?.x ?? 0) + (navigationBox?.width ?? 0) / 2,
  );
};

const expectMobileWorkflowSeparators = async (page: Page): Promise<void> => {
  const row = page.locator(".github-workflow-table tbody tr:not(.empty-table-row)").first();

  await row.scrollIntoViewIfNeeded();
  await expect(row).toHaveCSS("border-bottom-style", "solid");

  for (const cell of await row.locator("td").all()) {
    await expect(cell).toHaveCSS("border-bottom-style", "none");
  }
};

const captureApprovalReview = async (page: Page): Promise<void> => {
  const approvalCard = page.locator(".action-card").filter({ hasText: "Approve pull request" });
  const toggle = approvalCard.locator(".action-card__header");

  if ((await toggle.getAttribute("aria-expanded")) === "false") await toggle.click();

  await expect(toggle).toHaveAttribute("aria-expanded", "true");
  await expect(approvalCard.getByRole("button", { name: "Approve and open PR" })).toBeEnabled();
  await expect(approvalCard.getByRole("link", { name: "Compare changes with upstream" })).toHaveAttribute(
    "href",
    dashboard.approval_reviews["approve:proposal-discord"].compare_url,
  );
  await expect(approvalCard.getByRole("link", { name: "View failed GitHub run" })).toBeVisible();
  await expect(approvalCard.getByRole("link", { name: "failed release run" })).toBeVisible();
  await expect(approvalCard.getByText("Commits · 1")).toBeVisible();
  await expect(approvalCard).not.toContainText('{"subject"');
  await expect(approvalCard).not.toContainText("artifact://");
  await captureViewport(page, "test-results/dashboard-approval-desktop.png");
  await page.setViewportSize({ width: 390, height: 844 });
  await page.reload();

  if ((await toggle.getAttribute("aria-expanded")) === "false") await toggle.click();

  await expect(approvalCard.getByRole("link", { name: "Compare changes with upstream" })).toBeVisible();
  await expect(page.locator("body")).toHaveJSProperty("scrollWidth", 390);
  await approvalCard.locator(".approval-evidence").scrollIntoViewIfNeeded();
  await captureViewport(page, "test-results/dashboard-approval-mobile.png");
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.reload();
};

const verifyOperationKeyboardNavigation = async (page: Page): Promise<void> => {
  await expect(page.getByRole("heading", { name: "Repair operation" })).toBeFocused();
  await page.keyboard.press("Escape");

  const opener = page.getByRole("button", { name: "Open details for Repair operation op-repair-audacity-2" });

  await expect(opener).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("dialog", { name: "Repair operation" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(opener).toBeFocused();
};

test("capture key pages for design review", async ({ page }) => {
  await page.route("**/api/v1/dashboard", (route) => route.fulfill({ json: operationDashboard }));
  await page.route("**/api/v1/configuration", (route) => route.fulfill({ json: configuration }));
  await page.route("**/api/v1/action-events?**", (route) => route.fulfill({ json: actionEventPage }));
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Dashboard", level: 1 })).toBeVisible();
  await expect(page.getByRole("link", { name: "Dashboard" })).toBeVisible();
  await expect(page.getByText("Version: f6644d38b827")).toBeVisible();
  await expect(page.getByText("Observation:")).toBeVisible();
  await expect(page.getByText("Snapshot generated:")).toBeVisible();
  await expect(page.getByText("Browser refresh:")).toBeVisible();
  await expect(page.getByRole("button", { name: "Refresh dashboard" })).toHaveCount(0);
  await expect(page.getByText("Repositories", { exact: true })).toHaveCount(0);
  await expect(page.getByRole("link", { name: "View GitHub Actions" })).toHaveCSS("text-decoration-line", "none");
  await expect(page.getByRole("heading", { name: "Needs your decision" })).toBeVisible();
  await expect(page.getByRole("complementary", { name: "Monitor status" })).toHaveCount(0);
  await expect(page.getByRole("heading", { name: /Configuration errors/ })).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Settings" }).locator(".ds.badge")).toHaveText("1");

  const actionToggle = page.locator(".action-card__header").first();

  await expect(actionToggle).toHaveAttribute("aria-expanded", "false");
  await actionToggle.click();
  await expect(actionToggle).toHaveAttribute("aria-expanded", "true");
  await expect(page.getByRole("button", { name: "Start remediation" })).toBeVisible();
  await captureViewport(page, "test-results/dashboard-desktop.png");

  const failedWorkflows = page.getByRole("region", { name: "Failed GitHub workflows" });

  await expect(failedWorkflows.locator("th", { hasText: "Why it failed" })).toBeVisible();
  await expect(failedWorkflows.getByText(/configured download URL returns HTTP 404/)).toBeVisible();
  await expect(failedWorkflows.getByText("Open failed run")).toHaveCount(0);
  await expect(failedWorkflows.getByRole("link", { name: "Open failed workflow for discord" })).toHaveText(
    "Update Discord to 0.0.112",
  );
  await expect(failedWorkflows.locator("tbody tr").first().locator("td").last()).toHaveCSS("text-align", "center");

  const failedStatus = failedWorkflows.locator(".status-indicator").first();

  await expect(failedStatus).toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
  await expect(failedStatus).toHaveCSS("font-variant-caps", "normal");

  const failedWorkflowCells = failedWorkflows.locator("tbody tr").first().locator("td");

  for (let index = 0; index < (await failedWorkflowCells.count()); index += 1) {
    await expect(failedWorkflowCells.nth(index)).toHaveCSS("display", "table-cell");
  }

  await failedWorkflows.screenshot({ path: "test-results/dashboard-failures-desktop.png" });
  await captureApprovalReview(page);
  await page.goto("/workflows?view=failed");
  await expect(page.locator(".workflow-tabs a").first()).toHaveText("All");
  await expect(page.getByRole("heading", { name: "Operation history" })).toBeVisible();
  await expect(page.locator(".operation-table tbody")).toHaveCount(3);

  const repairRow = page.getByRole("row", { name: "Open details for Repair operation op-repair-audacity-2" });

  await repairRow.click();
  await expect(page.getByRole("dialog", { name: "Repair operation" })).toBeVisible();
  await verifyOperationKeyboardNavigation(page);
  await repairRow.click();
  await captureViewport(page, "test-results/workflows-history-desktop.png");

  const operationDetail = page.getByRole("dialog", { name: "Repair operation" });

  await expect(operationDetail.getByText("Validation failed · 3 of 3 attempts", { exact: true }).first()).toBeVisible();
  await expect(operationDetail.getByRole("heading", { name: "Actions phases", exact: true })).toBeVisible();
  await expect(operationDetail.getByRole("heading", { name: "Operation lineage" })).toBeVisible();
  await expect(operationDetail.locator(".operation-attempt[open] .operation-evidence-list code").first()).toBeVisible();
  await captureViewport(page, "test-results/workflows-desktop.png");
  await operationDetail.getByRole("link", { name: "Expand operation" }).click();
  await expect(page).toHaveURL(/\/workflows\/operations\/op-repair-audacity-2\?view=failed$/);
  await expect(page.getByRole("heading", { name: "Snapforge operation", level: 1 })).toBeVisible();
  await expect(page.getByRole("region", { name: "Repair operation" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Operation history" })).toHaveCount(0);
  await captureViewport(page, "test-results/workflows-expanded-desktop.png");
  await page.getByRole("link", { name: "Collapse to fly-out" }).click();
  await expect(page.getByRole("dialog", { name: "Repair operation" })).toBeVisible();
  await page.goto("/workflows/runs/op-repair-audacity-2?view=failed");
  await page.reload();
  await expect(page.getByRole("region", { name: "Repair operation" })).toBeVisible();
  await captureConfigurationDesktop(page);
  await captureAuditDesktop(page);
  await page.setViewportSize({ width: 864, height: 900 });
  await page.goto("/");
  await expectBrandTagBesideTitle(page);
  await page.getByRole("button", { name: "Collapse navigation" }).click();
  await expect(page.locator(".monitor-navigation")).toHaveCSS("width", "64px");

  for (const tableShell of await page.locator(".github-workflow-table-shell").all()) {
    const dimensions = await tableShell.evaluate((element) => ({
      clientWidth: element.clientWidth,
      scrollWidth: element.scrollWidth,
    }));

    expect(dimensions.scrollWidth).toBeLessThanOrEqual(dimensions.clientWidth);
  }

  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(864);
  await captureViewport(page, "test-results/dashboard-tablet-collapsed.png");
  await page.setViewportSize({ width: 768, height: 900 });
  await page.goto("/");

  const compactNavigation = page.locator(".monitor-navigation");

  await expect(compactNavigation).toHaveAttribute("data-expanded", "false");
  await expect(compactNavigation).toHaveCSS("width", "64px");
  await expectCollapsedBrandTagCentered(page);

  const compactNavigationBox = await compactNavigation.boundingBox();
  const expandNavigationBox = await page.getByRole("button", { name: "Expand navigation" }).boundingBox();

  expect(compactNavigationBox).not.toBeNull();
  expect(expandNavigationBox).not.toBeNull();
  expect((expandNavigationBox?.x ?? 0) + (expandNavigationBox?.width ?? 0) / 2).toBe(
    (compactNavigationBox?.x ?? 0) + (compactNavigationBox?.width ?? 0) / 2,
  );

  for (const tableShell of await page.locator(".github-workflow-table-shell").all()) {
    const dimensions = await tableShell.evaluate((element) => ({
      clientWidth: element.clientWidth,
      scrollWidth: element.scrollWidth,
    }));

    expect(dimensions.scrollWidth).toBeLessThanOrEqual(dimensions.clientWidth);
  }

  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(768);
  await captureViewport(page, "test-results/dashboard-compact.png");
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Needs your decision" })).toBeVisible();
  await page.locator(".action-card__header").first().click();
  await expect(page.getByRole("button", { name: "Start remediation" })).toBeVisible();
  await captureViewport(page, "test-results/dashboard-mobile.png");
  await expectMobileWorkflowSeparators(page);
  await captureViewport(page, "test-results/dashboard-mobile-tables.png");
  await captureWorkflowsIndexMobile(page);
  await page.getByRole("row", { name: "Open details for Repair operation op-repair-audacity-2" }).click();
  await expect(page.getByRole("dialog", { name: "Repair operation" })).toHaveCSS("width", "390px");
  await captureViewport(page, "test-results/workflows-history-mobile.png");
  await captureAuditMobile(page);
  await page.goto("/workflows?view=failed&operation=op-repair-audacity-2");
  await expect(page.getByRole("dialog", { name: "Repair operation" })).toHaveCSS("width", "390px");
  await captureViewport(page, "test-results/workflows-mobile.png");
  await page.getByRole("link", { name: "Expand operation" }).click();
  await expect(page.getByRole("region", { name: "Repair operation" })).toHaveCSS("position", "static");
  await captureViewport(page, "test-results/workflows-expanded-mobile.png");
});

test("capture a quiet dashboard without pending decisions", async ({ page }) => {
  await page.route("**/api/v1/dashboard", (route) =>
    route.fulfill({
      json: {
        ...dashboard,
        findings: [],
        action_items: [],
        failed_runs: [],
        in_progress_runs: [],
        executions: [],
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
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.goto("/");
  await expect(page.getByText("No decisions pending.")).toBeVisible();
  await captureViewport(page, "test-results/dashboard-quiet-desktop.png");
});
