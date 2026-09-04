import { expect, test } from "@playwright/test";

const dashboard = {
  schema_version: 3,
  collected_at: "2026-09-03T15:00:00Z",
  repository_source: "snapcrafters/tokenator:tokenator.yaml",
  repositories: ["snapcrafters/discord", "snapcrafters/spotify", "snapcrafters/code"],
  failed_runs: [
    {
      repo: "snapcrafters/discord",
      id: 771,
      name: "Build",
      display_title: "Update Discord to 0.0.112",
      role: "update",
      conclusion: "failure",
      run_attempt: 2,
      updated_at: "2026-09-03T14:12:00Z",
      html_url: "https://github.com/snapcrafters/discord/actions/runs/771",
    },
    {
      repo: "snapcrafters/spotify",
      id: 772,
      name: "Release",
      display_title: "Promote revision 91 to stable",
      role: "promote-to-stable",
      conclusion: "failure",
      run_attempt: 1,
      updated_at: "2026-09-03T13:20:00Z",
      html_url: "https://github.com/snapcrafters/spotify/actions/runs/772",
    },
  ],
  in_progress_runs: [
    {
      repo: "snapcrafters/code",
      id: 773,
      name: "Build",
      display_title: "Update code to 1.104.0",
      role: "update",
      status: "in_progress",
      run_attempt: 1,
      updated_at: "2026-09-03T14:50:00Z",
      html_url: "https://github.com/snapcrafters/code/actions/runs/773",
    },
  ],
  disabled_workflows: [],
  workflow_filename_drift: [],
  pull_requests: [
    {
      repo: "snapcrafters/code",
      number: 182,
      title: "chore: update code to 1.104.0",
      url: "https://github.com/snapcrafters/code/pull/182",
    },
  ],
  testing_issues: [
    {
      repo: "snapcrafters/telegram-desktop",
      number: 44,
      title: "Candidate needs testing on arm64",
      url: "https://github.com/snapcrafters/telegram-desktop/issues/44",
    },
  ],
  config_errors: [],
  classifications: [],
  actions: [],
  audit_log: [],
  findings: [
    {
      id: "finding-discord",
      repository: "snapcrafters/discord",
      kind: "workflow-failure",
      status: "open",
      summary: "Snapcraft cannot find the upstream archive",
      source_url: "https://github.com/snapcrafters/discord/actions/runs/771",
      first_seen_at: "2026-09-03T14:12:00Z",
      last_seen_at: "2026-09-03T14:12:00Z",
    },
  ],
  action_items: [
    {
      id: "review:discord",
      kind: "classification-review",
      repository: "snapcrafters/discord",
      finding_id: "finding-discord",
      title: "Classify Snapcraft cannot find the upstream archive",
      summary: "The download step returned HTTP 404 after the upstream release changed its asset naming.",
      state: "pending",
      binding_hash: "visual",
      nonce: "visual",
      created_at: "2026-09-03T14:14:00Z",
    },
  ],
  executions: [
    {
      id: "remediate:finding-discord:1",
      parent_id: "finding:finding-discord:2",
      kind: "remediation",
      repository: "snapcrafters/discord",
      finding_id: "finding-discord",
      status: "running",
      attempts: 1,
      created_at: "2026-09-03T14:20:00Z",
      updated_at: "2026-09-03T14:29:00Z",
      started_at: "2026-09-03T14:20:00Z",
      queue: "agent-remediation",
    },
    {
      id: "repository-scan:snapcrafters-spotify:99",
      kind: "repository-scan",
      repository: "snapcrafters/spotify",
      status: "failed",
      attempts: 3,
      created_at: "2026-09-03T13:00:00Z",
      updated_at: "2026-09-03T13:07:00Z",
      error: "GitHub API request failed after retries",
    },
    {
      id: "repository-scan:snapcrafters-code:98",
      kind: "repository-scan",
      repository: "snapcrafters/code",
      status: "succeeded",
      attempts: 1,
      created_at: "2026-09-03T12:00:00Z",
      updated_at: "2026-09-03T12:02:00Z",
    },
    {
      id: "validate:finding-old:1",
      kind: "snap-validation",
      repository: "snapcrafters/obs-studio",
      status: "cancelled",
      attempts: 1,
      created_at: "2026-09-03T11:00:00Z",
      updated_at: "2026-09-03T11:18:00Z",
    },
  ],
  csrf_token: "visual",
  configuration: {
    "maintenance-schedule": "0 0 * * * *",
    "scheduler-enabled": true,
    "write-actions": true,
    "validation-timeout": 7200000000000,
    "validation-architecture": "amd64",
    "agent-provider": "codex-cli",
    "agent-launcher": "rootless-podman",
    "agent-network": "outbound",
    "agent-model": "configured by profile",
    "tokenator-repository": "snapcrafters/tokenator",
    "tokenator-path": "tokenator.yaml",
  },
  monitor: { running: true, engine: "dbos-sqlite", last_finished: "2026-09-03T15:00:00Z" },
  summary: { repository_count: 124, failed_count: 2, in_progress_count: 1, needs_review_count: 1, health: "attention" },
};

test("capture key pages for design review", async ({ page }) => {
  await page.route("**/api/v1/dashboard", (route) => route.fulfill({ json: dashboard }));
  await page.route("**/api/v1/executions/**", (route) =>
    route.fulfill({
      json: {
        ...dashboard.executions[0],
        workflow_name: "maintenance.remediate",
        executor_id: "snapforge-staging",
        application_version: "visual",
        steps: [
          {
            id: 1,
            name: "resolve-remediation-base",
            started_at: "2026-09-03T14:20:00Z",
            completed_at: "2026-09-03T14:20:03Z",
            output: { branch: "main", sha: "31e783beb151" },
          },
          { id: 2, name: "invoke-remediation-agent", started_at: "2026-09-03T14:20:04Z" },
        ],
      },
    }),
  );
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Needs your decision" })).toBeVisible();
  const actionToggle = page.locator(".action-card__header").first();
  await expect(actionToggle).toHaveAttribute("aria-expanded", "false");
  await actionToggle.click();
  await expect(actionToggle).toHaveAttribute("aria-expanded", "true");
  await expect(page.getByRole("button", { name: "Start remediation" })).toBeVisible();
  await page.screenshot({ path: "test-results/dashboard-desktop.png", fullPage: true });
  await page.goto("/workflows?view=in-flight&execution=remediate%3Afinding-discord%3A1");
  await expect(page.getByRole("heading", { name: "Durable steps" })).toBeVisible();
  await expect(page.getByText("Pins the exact source revision the proposed fix will be based on.")).toBeVisible();
  await page.getByText("View JSON result").click();
  await expect(page.getByText('"branch": "main"')).toBeVisible();
  await expect(page.getByRole("dialog", { name: "remediation" })).toHaveCSS("height", "1000px");
  await expect(page.locator(".workflow-table tbody td").nth(1)).toHaveCSS("display", "table-cell");
  await expect(page.locator(".workflow-table tbody td").nth(1)).toHaveCSS("border-bottom-style", "solid");
  await page.screenshot({ path: "test-results/workflows-desktop.png", fullPage: true });
  await page.goto("/configuration/agent");
  await expect(page.getByRole("heading", { name: "Agent runtime" })).toBeVisible();
  await page.screenshot({ path: "test-results/configuration-desktop.png", fullPage: true });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Needs your decision" })).toBeVisible();
  await page.locator(".action-card__header").first().click();
  await expect(page.getByRole("button", { name: "Start remediation" })).toBeVisible();
  await page.screenshot({ path: "test-results/dashboard-mobile.png", fullPage: true });
  await page.goto("/workflows?view=in-flight&execution=remediate%3Afinding-discord%3A1");
  await expect(page.getByRole("dialog", { name: "remediation" })).toHaveCSS("width", "390px");
  await page.screenshot({ path: "test-results/workflows-mobile.png", fullPage: true });
});
