import { expect, test, type Page } from "@playwright/test";

import { dashboard } from "./dashboard-fixture";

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

const scheduledSteps = [
  {
    id: 1,
    name: "collect-expired-artifacts",
    completed_at: "2026-09-03T12:00:01Z",
  },
  {
    id: 2,
    name: "discover-tokenator-repositories",
    completed_at: "2026-09-03T12:00:02Z",
    output: ["code", "routine"],
  },
  {
    id: 3,
    name: "maintenance.repository-scan",
    child_execution_id: "repository-scan:snapcrafters-code:98",
  },
  {
    id: 4,
    name: "maintenance.repository-scan",
    child_execution_id: "repository-scan:snapcrafters-routine:98",
  },
];

const repositorySteps = [
  {
    id: 1,
    name: "collect-repository",
    started_at: "2026-09-03T12:00:00Z",
    completed_at: "2026-09-03T12:01:00Z",
  },
  {
    id: 2,
    name: "publish-repository-findings",
    started_at: "2026-09-03T12:01:00Z",
    completed_at: "2026-09-03T12:02:00Z",
    output: [
      {
        finding: {
          id: "finding-code",
          status: "open",
          summary: "Build workflow failed",
          source_url: "https://github.com/snapcrafters/code/actions/runs/773",
        },
      },
    ],
  },
  {
    id: 3,
    name: "maintenance.finding",
    child_execution_id: "finding:finding-code:1",
    started_at: "2026-09-03T12:02:00Z",
  },
];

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
  await expect(page.getByRole("dialog", { name: "remediation" })).toBeVisible();
  await page.getByRole("button", { name: "Close execution details" }).click();
  await captureViewport(page, "test-results/audit-log-desktop.png");
};

const captureAuditMobile = async (page: Page): Promise<void> => {
  await page.goto("/audit-log");

  const columns = await page
    .locator(".audit-filters")
    .evaluate((element) => getComputedStyle(element).gridTemplateColumns);

  expect(columns.split(" ")).toHaveLength(1);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
  await captureViewport(page, "test-results/audit-log-mobile.png");
  expect(
    await page.locator(".audit-table-shell").evaluate((element) => element.scrollWidth <= element.clientWidth),
  ).toBe(true);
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

  const runControl = page.locator(".workflow-run-control");

  await expect(runControl).toHaveCSS("flex-direction", "column");
  await expect(runControl.getByRole("button", { name: "Run now" })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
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

  await expect(approvalCard.locator(".action-card__header")).toHaveAttribute("aria-expanded", "true");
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
  await expect(approvalCard.getByRole("link", { name: "Compare changes with upstream" })).toBeVisible();
  await expect(page.locator("body")).toHaveJSProperty("scrollWidth", 390);
  await approvalCard.locator(".approval-evidence").scrollIntoViewIfNeeded();
  await captureViewport(page, "test-results/dashboard-approval-mobile.png");
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.reload();
  await approvalCard.getByRole("link", { name: "Review patch and logs" }).click();
  await expect(page).toHaveURL(/\/workflows\/runs\/remediate%3Afinding-discord%3A1/);
  await expect(page.getByRole("heading", { name: "Run output", exact: true })).toBeVisible();
};

const verifyRunKeyboardNavigation = async (page: Page): Promise<void> => {
  await expect(page.getByRole("heading", { name: "Run scheduled discovery" })).toBeFocused();
  await page.keyboard.press("Escape");

  const opener = page.getByRole("button", { name: "Open details for Run scheduled discovery" });

  await expect(opener).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("dialog", { name: "Run scheduled discovery" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(opener).toBeFocused();
};

test("capture key pages for design review", async ({ page }) => {
  await page.route("**/api/v1/dashboard", (route) => route.fulfill({ json: dashboard }));
  await page.route("**/api/v1/configuration", (route) => route.fulfill({ json: configuration }));
  await page.route("**/api/v1/action-events?**", (route) => route.fulfill({ json: actionEventPage }));
  await page.route("**/api/v1/executions?**", (route) => {
    const view = new URL(route.request().url()).searchParams.get("view") ?? "in-flight";
    const byID = new Map(dashboard.executions.map((execution) => [execution.id, execution]));

    const run = (rootID: string, executionIDs: string[], status: string, artifacts: object[] = []): object => ({
      root: byID.get(rootID),
      executions: executionIDs.map((id) => byID.get(id)),
      status,
      artifacts,
    });

    const patch = {
      id: "0000000000000000000000000000000000000000000000000000000000000000",
      kind: "patch",
      label: "Patch",
      size: 2048,
      created_at: "2026-09-03T14:24:00Z",
      url: "/api/v1/executions/remediate:finding-discord:1/artifacts/0000000000000000000000000000000000000000000000000000000000000000",
      repository: "snapcrafters/discord",
      execution_id: "remediate:finding-discord:1",
    };

    const agent = {
      id: "1111111111111111111111111111111111111111111111111111111111111111",
      kind: "agent-log",
      label: "Agent log",
      size: 4096,
      created_at: "2026-09-03T14:24:00Z",
      url: "/api/v1/executions/remediate:finding-discord:1/artifacts/1111111111111111111111111111111111111111111111111111111111111111",
      repository: "snapcrafters/discord",
      execution_id: "remediate:finding-discord:1",
      summary: "Removed the conflicting architecture input so the snap manifest remains authoritative.",
      disposition: "change-proposed",
    };

    const latest = run(
      "finding:finding-discord:2",
      ["finding:finding-discord:2", "remediate:finding-discord:1"],
      "in-flight",
      [patch, agent],
    );

    const failed = [
      run("repository-scan:snapcrafters-spotify:99", ["repository-scan:snapcrafters-spotify:99"], "failed"),
      run(
        "sched-hourly-repository-discovery-2026-09-03T12:00:00Z",
        [
          "sched-hourly-repository-discovery-2026-09-03T12:00:00Z",
          "repository-scan:snapcrafters-code:98",
          "repository-scan:snapcrafters-routine:98",
          "finding:finding-code:1",
          "remediate:finding-code:1",
        ],
        "failed",
        [
          { ...patch, repository: "snapcrafters/code" },
          { ...agent, repository: "snapcrafters/code" },
        ],
      ),
    ];

    let runs: object[] = [latest, ...failed];

    if (view === "in-flight") runs = [latest];

    if (view === "failed") runs = failed;

    if (view === "cancelled") runs = [run("validate:finding-old:1", ["validate:finding-old:1"], "cancelled")];

    if (view === "completed") runs = [];

    return route.fulfill({
      json: { latest, runs, page: 1, page_size: 10, has_previous: false, has_next: view === "all" },
    });
  });
  await page.route("**/api/v1/executions/**", (route) => {
    const path = new URL(route.request().url()).pathname;

    if (path.includes("/artifacts/")) {
      return route.fulfill({
        status: 206,
        contentType: "text/plain",
        headers: { "Content-Range": "bytes 0-63/64" },
        body: "@@ -1 +1 @@\n-base: core20\n+base: core22\n",
      });
    }

    const id = decodeURIComponent(path.split("/api/v1/executions/")[1]?.split("/")[0] ?? "");
    const selected = dashboard.executions.find((execution) => execution.id === id) ?? dashboard.executions[0];

    const workflowSteps = [
      {
        id: 1,
        name: "resolve-remediation-base",
        started_at: "2026-09-03T14:20:00Z",
        completed_at: "2026-09-03T14:20:03Z",
        output: { branch: "main", sha: "31e783beb151" },
      },
      { id: 2, name: "invoke-remediation-agent", started_at: "2026-09-03T14:20:04Z" },
      {
        id: 3,
        name: "maintenance.repository-scan",
        started_at: "2026-09-03T14:20:05Z",
        child_execution_id: "repository-scan:snapcrafters-code:98",
      },
      {
        id: 4,
        name: "maintenance.repository-scan",
        started_at: "2026-09-03T14:20:05Z",
        child_execution_id: "repository-scan:snapcrafters-routine:98",
      },
      { id: 5, name: "DBOS.recv", completed_at: "2026-09-03T14:20:06Z" },
      { id: 6, name: "DBOS.sleep", completed_at: "2026-09-03T14:20:07Z" },
      {
        id: 7,
        name: "DBOS.getResult",
        completed_at: "2026-09-03T14:20:08Z",
        error: "DBOS Error MaxStepRetriesExceeded: repeated child failure",
      },
    ];

    const patchArtifact = {
      id: "0000000000000000000000000000000000000000000000000000000000000000",
      kind: "patch",
      label: "Patch",
      size: 2048,
      created_at: "2026-09-03T14:24:00Z",
      url: "/api/v1/executions/remediate:finding-discord:1/artifacts/0000000000000000000000000000000000000000000000000000000000000000",
    };

    const agentLogArtifact = {
      id: "1111111111111111111111111111111111111111111111111111111111111111",
      kind: "agent-log",
      label: "Agent log",
      size: 4096,
      created_at: "2026-09-03T14:24:00Z",
      url: "/api/v1/executions/remediate:finding-discord:1/artifacts/1111111111111111111111111111111111111111111111111111111111111111",
      summary: "Removed the conflicting architecture input so the snap manifest remains authoritative.",
      disposition: "change-proposed",
    };

    let steps: object[] = workflowSteps;

    if (selected.kind === "repository-scan") steps = repositorySteps;

    if (selected.kind === "maintenance.scheduled-discovery") steps = scheduledSteps;

    return route.fulfill({
      json: {
        ...selected,
        workflow_name: "maintenance.remediate",
        executor_id: "snapforge-staging",
        application_version: "visual",
        steps,
        artifacts: selected.kind === "maintenance.scheduled-discovery" ? [] : [patchArtifact],
        related_artifacts:
          selected.kind === "maintenance.scheduled-discovery"
            ? [patchArtifact, agentLogArtifact].map((artifact) => ({
                ...artifact,
                repository: "snapcrafters/code",
                execution_id: "remediate:finding-code:1",
              }))
            : [],
      },
    });
  });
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
  await page.goto("/workflows?view=failed");
  await expect(page.locator(".workflow-tabs a").first()).toHaveText("All");
  await expect(page.getByRole("heading", { name: "Latest parent run" })).toHaveCount(0);
  await expect(page.getByText("Latest parent run", { exact: true })).toBeVisible();
  await expect(page.getByText(/Starts the regular inventory scan/)).toHaveCount(0);
  await expect(page.locator(".parent-run-table tbody")).toHaveCount(2);

  const scheduledRun = page.locator(".parent-run-table tbody").nth(1);

  await expect(scheduledRun.getByRole("button", { name: /Expand Run/ })).toHaveCount(0);
  await scheduledRun.locator(".parent-run-row").click();
  await expect(page.getByRole("dialog", { name: "Run scheduled discovery" })).toBeVisible();
  await verifyRunKeyboardNavigation(page);
  await captureViewport(page, "test-results/workflows-history-desktop.png");
  await page.goto("/workflows?view=in-flight&execution=remediate%3Afinding-discord%3A1");
  await expect(page.getByRole("link", { name: "Open DBOS Console" })).toHaveCount(0);
  await expect(page.getByRole("heading", { name: "Steps", exact: true })).toBeVisible();
  await expect(page.locator(".workflow-detail")).not.toContainText("DBOS.recv");
  await expect(page.locator(".workflow-detail")).not.toContainText("DBOS.sleep");
  await expect(page.locator(".workflow-detail")).not.toContainText("DBOS.getResult");
  await expect(page.getByText("Pins the exact source revision the proposed fix will be based on.")).toBeVisible();
  await expect(page.getByText("Latest parent run", { exact: true })).toBeVisible();
  await expect(page.getByText("Patch", { exact: true })).toBeVisible();

  const approvalLink = page.getByRole("link", { name: "Review and decide on the Dashboard" });

  await expect(approvalLink).toBeVisible();
  await approvalLink.click();
  await captureApprovalReview(page);
  await page.goto("/workflows?view=in-flight&execution=remediate%3Afinding-discord%3A1");
  await page.getByText("Patch", { exact: true }).click();
  await expect(page.locator(".diff-line--addition")).toContainText("+base: core22");
  await expect(page.getByRole("link", { name: "Open standalone" })).toBeVisible();
  await expect(page.locator(".step-marker")).toHaveCount(4);

  const scanList = page.locator(".repository-scan-list--activity");

  await expect(page.getByText("Follow-up activity", { exact: true })).toBeVisible();
  await expect(scanList.getByRole("link", { name: "code" })).toBeVisible();
  await expect(scanList.getByRole("img", { name: "Remediation failed" })).toBeVisible();
  await expect(scanList.getByText("Remediation failed", { exact: false })).toBeVisible();
  await expect(scanList.locator(".status-indicator")).toHaveCount(0);
  await expect(scanList).not.toContainText("Executes the durable");
  await scanList.getByRole("button", { name: "Show finding flow for code" }).click();

  const downstreamClassification = scanList.getByText("Finding handling", { exact: true });

  await expect(downstreamClassification).toBeVisible();
  await expect(downstreamClassification).toHaveCSS("font-size", "12px");

  const repositoryLinkX = (await scanList.getByRole("link", { name: "code" }).boundingBox())?.x ?? 0;
  const downstreamLinkX = (await downstreamClassification.boundingBox())?.x ?? 0;

  expect(downstreamLinkX - repositoryLinkX).toBeLessThan(32);
  await expect(scanList.getByText("Remediation", { exact: true })).toBeVisible();
  await expect(scanList.getByRole("link", { name: "Finding handling" })).toHaveCount(0);
  await expect(scanList.getByRole("link", { name: "Remediation" })).toHaveCount(0);

  const repositoryScans = page.locator(".repository-scans");

  await expect(repositoryScans.getByText("2 completed", { exact: true })).toBeVisible();
  await expect(page.getByText("Routine scans", { exact: true })).toHaveCount(0);
  await expect(repositoryScans.getByRole("link", { name: "routine" })).not.toBeVisible();
  await repositoryScans.locator("summary").click();
  await expect(repositoryScans.getByRole("link", { name: "routine" })).toBeVisible();
  await expect(scanList).toHaveCSS("border-top-style", "none");
  await page.getByText("JSON result", { exact: true }).click();
  await expect(page.locator(".json-result")).toContainText('"branch": "main"');
  await expect(page.locator(".json-token--key").first()).toHaveCSS("color", /.+/);
  await expect(page.getByRole("link", { name: "Open in new tab" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Download JSON" })).toBeVisible();
  await expect(page.getByRole("dialog", { name: "remediation" })).toHaveCSS("height", "1000px");
  await expect(page.locator(".parent-run-table tbody td").nth(1)).toHaveCSS("display", "table-cell");
  await expect(page.locator(".parent-run-table tbody td").nth(1)).toHaveCSS("border-bottom-style", "solid");
  await captureViewport(page, "test-results/workflows-desktop.png");
  await page.getByRole("link", { name: "Expand run" }).click();
  await expect(page).toHaveURL(/\/workflows\/runs\/remediate%3Afinding-discord%3A1\?view=in-flight$/);
  await expect(page.getByRole("heading", { name: "Snapforge run", level: 1 })).toBeVisible();
  await expect(page.getByRole("region", { name: "remediation" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Run history" })).not.toBeVisible();
  await expect(page.locator(".diff-line--addition")).toContainText("+base: core22");
  await expect(page.locator(".json-result")).toContainText('"branch": "main"');
  await expect(page.getByRole("link", { name: "Download", exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "Copy" })).toBeEnabled();

  const wrapLines = page.getByRole("button", { name: "Wrap lines" });

  await expect(wrapLines).toHaveAttribute("aria-pressed", "true");
  await wrapLines.click();
  await expect(wrapLines).toHaveAttribute("aria-pressed", "false");
  await captureViewport(page, "test-results/workflows-expanded-desktop.png");
  await page.getByRole("link", { name: "Collapse to fly-out" }).click();
  await expect(page.getByRole("dialog", { name: "remediation" })).toBeVisible();
  await expect(page.locator(".diff-line--addition")).toBeVisible();
  await expect(page.locator(".json-result")).toBeVisible();
  await page.locator(".repository-scan-list--activity").getByRole("link", { name: "code" }).click();
  await expect(page.getByRole("link", { name: "Back to scheduled discovery" })).toBeVisible();
  await expect(page).toHaveURL(/return=remediate%3Afinding-discord%3A1$/);

  const repositoryDetail = page.locator(".workflow-detail");

  await expect(page.getByRole("heading", { name: "Repository activity" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Repository outcome" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Build workflow failed" })).toBeVisible();
  await expect(page.getByText("Remediation failed", { exact: true })).toBeVisible();
  await expect(page.getByText("The authenticated GitHub account could not create the expected fork.")).toBeVisible();
  await expect(page.getByText("Non-transient · authoritative", { exact: true })).toBeVisible();

  const runOutput = page.getByRole("region", { name: "Run output" });

  await expect(runOutput).toBeVisible();
  await expect(runOutput.getByText("Patch", { exact: true })).toBeVisible();
  await expect(repositoryDetail.getByText("maintenance.repository-scan", { exact: true })).toHaveCount(0);
  await expect(repositoryDetail.getByText("publish-repository-findings", { exact: true })).toHaveCount(0);

  const technicalExecution = repositoryDetail.locator(".technical-execution");

  await expect(technicalExecution).not.toHaveAttribute("open", "");
  await expect(repositoryDetail.locator(".detail-metadata")).not.toBeVisible();

  const delegatedStep = repositoryDetail.locator(".step-list > li").filter({ hasText: "Classify detected issue" });

  await expect(delegatedStep).not.toBeVisible();

  const consolidatedReport = page.locator(".execution-report");

  await expect(consolidatedReport.getByText("Consolidated JSON report", { exact: true })).toBeVisible();
  await captureViewport(page, "test-results/workflows-repository-outcome-desktop.png");
  await technicalExecution.getByText("Technical execution", { exact: true }).click();
  await expect(repositoryDetail.locator(".detail-metadata dd").first()).toHaveCSS("font-size", "14px");
  await expect(delegatedStep).toContainText("Completed");
  await expect(delegatedStep).not.toContainText("In progress");

  const childRunsHeading = page.getByRole("heading", { name: "Child runs" });

  await expect(childRunsHeading).toBeVisible();

  const childRunsX = (await childRunsHeading.boundingBox())?.x;
  const stepsX = (await page.getByRole("heading", { name: "Steps", exact: true }).boundingBox())?.x;

  expect(childRunsX).toBe(stepsX);
  await expect(page.getByText("Handle finding", { exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: "Handle finding" })).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Open technical run" })).toHaveCount(0);
  await consolidatedReport.getByText("Consolidated JSON report", { exact: true }).click();
  await expect(consolidatedReport.locator(".json-result")).toContainText('"follow_up_executions"');
  await expect(consolidatedReport.locator(".json-result")).toContainText('"classifications"');
  await page.goto("/workflows?view=completed&execution=sched-hourly-repository-discovery-2026-09-03T12%3A00%3A00Z");
  await expect(page.getByText("Latest parent run", { exact: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Child runs" })).toHaveCount(0);
  await expect(page.getByText("Repository scans", { exact: true })).toBeVisible();
  await expect(page.getByText("View inventory", { exact: true })).toHaveCount(0);

  const compactStepTimes = page.locator(".step-list__compact-setup small");

  await expect(compactStepTimes).toHaveCount(2);
  await expect(compactStepTimes.first()).toHaveCSS("white-space", "nowrap");

  const firstTime = await compactStepTimes.nth(0).boundingBox();
  const secondTime = await compactStepTimes.nth(1).boundingBox();
  const firstTimeRight = (firstTime?.x ?? 0) + (firstTime?.width ?? 0);
  const secondTimeRight = (secondTime?.x ?? 0) + (secondTime?.width ?? 0);

  expect(Math.abs(firstTimeRight - secondTimeRight)).toBeLessThan(4);
  expect(firstTime?.height).toBe(secondTime?.height);
  expect((secondTime?.y ?? 0) - (firstTime?.y ?? 0)).toBeGreaterThanOrEqual(36);
  await expect(page.locator(".step-list")).toHaveCSS("padding-left", "0px");

  const timelineStyle = await page
    .locator(".step-list > li")
    .first()
    .evaluate((element) => getComputedStyle(element, "::before").borderInlineStartStyle);

  expect(timelineStyle).toBe("solid");
  await expect(page.getByRole("heading", { name: "Run output" })).toBeVisible();
  await expect(page.locator(".run-artifact-group").getByText("code", { exact: true })).toBeVisible();
  await expect(page.getByText("Not ready", { exact: true })).toBeVisible();
  await expect(page.getByText("Removed the conflicting architecture input", { exact: false })).toBeVisible();
  await page.goto("/workflows/runs/remediate%3Afinding-discord%3A1?view=in-flight");
  await page.reload();
  await expect(page.getByRole("region", { name: "remediation" })).toBeVisible();
  await page.goto("/workflows?view=failed&execution=remediate%3Afinding-code%3A1");
  await expect(page.getByText("What happened", { exact: true })).toBeVisible();
  await expect(page.getByText("Patch is not ready for approval", { exact: true })).toBeVisible();
  await expect(page.getByText("The authenticated GitHub account could not create the expected fork.")).toBeVisible();
  await expect(page.getByText("DBOS Error MaxStepRetriesExceeded", { exact: false })).not.toBeVisible();
  await expect(page.getByText("Technical details", { exact: true })).toBeVisible();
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
  await expect(page.locator(".parent-run-table tbody").first()).toHaveCSS("display", "block");
  await page.locator(".parent-run-table tbody").nth(1).locator(".parent-run-row").click();
  await expect(page.getByRole("dialog", { name: "Run scheduled discovery" })).toHaveCSS("width", "390px");
  await captureViewport(page, "test-results/workflows-history-mobile.png");
  await captureAuditMobile(page);
  await page.goto("/workflows?view=in-flight&execution=remediate%3Afinding-discord%3A1");
  await expect(page.getByRole("dialog", { name: "remediation" })).toHaveCSS("width", "390px");
  await captureViewport(page, "test-results/workflows-mobile.png");
  await page.getByRole("link", { name: "Expand run" }).click();
  await expect(page.getByRole("region", { name: "remediation" })).toHaveCSS("position", "static");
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
