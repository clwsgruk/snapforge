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
  config_errors: [{ scope: "inventory", message: "One repository entry is invalid." }],
  classifications: [],
  actions: [],
  audit_log: [],
  findings: [
    {
      id: "finding-discord",
      repository: "snapcrafters/discord",
      kind: "failed-run",
      status: "open",
      summary: "Snapcraft cannot find the upstream archive",
      source_url: "https://github.com/snapcrafters/discord/actions/runs/771",
      first_seen_at: "2026-09-03T14:12:00Z",
      last_seen_at: "2026-09-03T14:12:00Z",
    },
  ],
  classification_history: [
    {
      id: "classification-discord-1",
      finding_id: "finding-discord",
      repository: "snapcrafters/discord",
      revision: 1,
      classifier_id: "agent:codex",
      disposition: "non-transient",
      confidence: 0.98,
      summary: "The upstream release changed its archive naming, so the configured download URL returns HTTP 404.",
      evidence: ["The download step returned HTTP 404."],
      authoritative: true,
      created_at: "2026-09-03T14:13:00Z",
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
    {
      id: "approve:proposal-discord",
      kind: "remediation-approval",
      repository: "snapcrafters/discord",
      finding_id: "finding-discord",
      execution_id: "remediate:finding-discord:1",
      proposal_id: "proposal-discord",
      title: "Approve pull request: update the upstream archive",
      summary: "The patch passed snap validation and was staged to clwsgruk/discord.",
      state: "pending",
      binding_hash: "visual-approval",
      nonce: "visual-approval",
      created_at: "2026-09-03T14:29:00Z",
    },
  ],
  executions: [
    {
      id: "sched-hourly-repository-discovery-2026-09-03T12:00:00Z",
      kind: "maintenance.scheduled-discovery",
      repository: "",
      status: "succeeded",
      attempts: 1,
      created_at: "2026-09-03T12:00:00Z",
      updated_at: "2026-09-03T12:00:01Z",
    },
    {
      id: "finding:finding-discord:2",
      kind: "finding-lifecycle",
      repository: "snapcrafters/discord",
      finding_id: "finding-discord",
      status: "running",
      attempts: 1,
      created_at: "2026-09-03T14:19:00Z",
      updated_at: "2026-09-03T14:29:00Z",
      started_at: "2026-09-03T14:19:00Z",
    },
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
      parent_id: "sched-hourly-repository-discovery-2026-09-03T12:00:00Z",
      kind: "repository-scan",
      repository: "snapcrafters/code",
      status: "succeeded",
      attempts: 1,
      created_at: "2026-09-03T12:00:00Z",
      updated_at: "2026-09-03T12:02:00Z",
    },
    {
      id: "repository-scan:snapcrafters-routine:98",
      parent_id: "sched-hourly-repository-discovery-2026-09-03T12:00:00Z",
      kind: "repository-scan",
      repository: "snapcrafters/routine",
      status: "succeeded",
      attempts: 1,
      created_at: "2026-09-03T12:00:00Z",
      updated_at: "2026-09-03T12:01:00Z",
    },
    {
      id: "finding:finding-code:1",
      parent_id: "repository-scan:snapcrafters-code:98",
      kind: "finding",
      repository: "snapcrafters/code",
      status: "succeeded",
      attempts: 1,
      created_at: "2026-09-03T12:02:01Z",
      updated_at: "2026-09-03T12:02:05Z",
    },
    {
      id: "remediate:finding-code:1",
      parent_id: "finding:finding-code:1",
      kind: "remediation",
      repository: "snapcrafters/code",
      status: "failed",
      attempts: 1,
      created_at: "2026-09-03T12:02:06Z",
      updated_at: "2026-09-03T12:04:00Z",
      error:
        "DBOS Error MaxStepRetriesExceeded: Step stage-remediation-1 has exceeded its maximum of 2 retries: authenticated GitHub actor did not create expected fork clwsgruk/code",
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
      },
      {
        id: 3,
        name: "maintenance.finding",
        child_execution_id: "finding:finding-code:1",
        started_at: "2026-09-03T12:02:00Z",
      },
    ];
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
    return route.fulfill({
      json: {
        ...selected,
        workflow_name: "maintenance.remediate",
        executor_id: "snapforge-staging",
        application_version: "visual",
        steps: selected.kind === "repository-scan" ? repositorySteps : workflowSteps,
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
  await expect(page.getByText("Last refreshed")).toBeVisible();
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
  await page.screenshot({ path: "test-results/dashboard-desktop.png", fullPage: true });
  const failedWorkflows = page.getByRole("region", { name: "Failed GitHub workflows" });
  await expect(failedWorkflows.locator("th", { hasText: "Why it failed" })).toBeVisible();
  await expect(failedWorkflows.getByText(/configured download URL returns HTTP 404/)).toBeVisible();
  await expect(failedWorkflows.getByText("Open failed run")).toHaveCount(0);
  await expect(failedWorkflows.getByRole("link", { name: "Open failed workflow for snapcrafters/discord" })).toHaveText(
    "Update Discord to 0.0.112",
  );
  await expect(failedWorkflows.locator("tbody tr").first().locator("td").last()).toHaveCSS("text-align", "center");
  const failedStatus = failedWorkflows.locator(".ds.chip").first();
  await expect(failedStatus).toHaveCSS("color", "oklch(1 0 0)");
  await expect(failedStatus).toHaveCSS("font-variant-caps", "all-small-caps");
  const failedWorkflowCells = failedWorkflows.locator("tbody tr").first().locator("td");
  for (let index = 0; index < (await failedWorkflowCells.count()); index += 1) {
    await expect(failedWorkflowCells.nth(index)).toHaveCSS("display", "table-cell");
  }
  await failedWorkflows.screenshot({ path: "test-results/dashboard-failures-desktop.png" });
  await page.goto("/workflows?view=failed");
  await expect(page.getByRole("heading", { name: "Latest parent run" })).toHaveCount(0);
  await expect(page.getByText("Latest parent run", { exact: true })).toBeVisible();
  await expect(page.locator(".parent-run-table tbody")).toHaveCount(2);
  const scheduledRun = page
    .locator(".parent-run-table tbody")
    .filter({ has: page.getByRole("button", { name: /Run scheduled discovery/ }) });
  await scheduledRun.getByRole("button", { name: /Run scheduled discovery/ }).click();
  await expect(scheduledRun.getByRole("heading", { name: "Agent results" })).toBeVisible();
  await expect(scheduledRun.getByText("Review change", { exact: true })).toBeVisible();
  await expect(scheduledRun.getByText("Stage remediation 1 failed after 2 attempts", { exact: false })).toBeVisible();
  await expect(scheduledRun).not.toContainText("MaxStepRetriesExceeded");
  await expect(scheduledRun.getByRole("link", { name: "View patch" })).toBeVisible();
  await page.screenshot({ path: "test-results/workflows-history-desktop.png", fullPage: true });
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
  const approvalCard = page.locator(".action-card").filter({ hasText: "Approve pull request" });
  await expect(approvalCard.locator(".action-card__header")).toHaveAttribute("aria-expanded", "true");
  await expect(approvalCard.getByRole("button", { name: "Approve and open PR" })).toBeVisible();
  await page.goto("/workflows?view=in-flight&execution=remediate%3Afinding-discord%3A1");
  await page.getByText("Patch", { exact: true }).click();
  await expect(page.locator(".diff-line--addition")).toContainText("+base: core22");
  await expect(page.getByRole("link", { name: "Open standalone" })).toBeVisible();
  await expect(page.locator(".step-marker")).toHaveCount(3);
  const scanList = page.locator(".repository-scan-list--activity");
  await expect(scanList.getByRole("link", { name: "code" })).toBeVisible();
  await expect(scanList.getByRole("img", { name: "Remediation failed" })).toBeVisible();
  await expect(scanList.getByText("Remediation failed", { exact: false })).toBeVisible();
  await expect(scanList.locator(".ds.chip")).toHaveCount(0);
  await expect(scanList).not.toContainText("Executes the durable");
  await scanList.getByRole("button", { name: "Show downstream work for code" }).click();
  const downstreamClassification = scanList.getByRole("link", { name: "Classification" });
  await expect(downstreamClassification).toBeVisible();
  await expect(downstreamClassification).toHaveCSS("font-size", "14px");
  await expect(scanList.getByRole("link", { name: "Remediation" })).toBeVisible();
  const routineScans = page.locator(".routine-scans");
  await expect(routineScans.getByText("1 completed without downstream work")).toBeVisible();
  await expect(routineScans.getByRole("link", { name: "routine" })).not.toBeVisible();
  await routineScans.locator("summary").click();
  await expect(routineScans.getByRole("link", { name: "routine" })).toBeVisible();
  await expect(scanList).toHaveCSS("border-top-style", "none");
  await page.getByText("JSON result", { exact: true }).click();
  await expect(page.locator(".json-result")).toContainText('"branch": "main"');
  await expect(page.locator(".json-token--key").first()).toHaveCSS("color", /.+/);
  await expect(page.getByRole("link", { name: "Open in new tab" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Download JSON" })).toBeVisible();
  await expect(page.getByRole("dialog", { name: "remediation" })).toHaveCSS("height", "1000px");
  await expect(page.locator(".parent-run-table tbody td").nth(1)).toHaveCSS("display", "table-cell");
  await expect(page.locator(".parent-run-table tbody td").nth(1)).toHaveCSS("border-bottom-style", "solid");
  await page.screenshot({ path: "test-results/workflows-desktop.png", fullPage: true });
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
  await page.screenshot({ path: "test-results/workflows-expanded-desktop.png", fullPage: true });
  await page.getByRole("link", { name: "Collapse to fly-out" }).click();
  await expect(page.getByRole("dialog", { name: "remediation" })).toBeVisible();
  await expect(page.locator(".diff-line--addition")).toBeVisible();
  await expect(page.locator(".json-result")).toBeVisible();
  await page.getByRole("link", { name: "code" }).click();
  await expect(page.getByRole("link", { name: "Back to scheduled discovery" })).toBeVisible();
  await expect(page).toHaveURL(/return=remediate%3Afinding-discord%3A1$/);
  const repositoryDetail = page.locator(".workflow-detail");
  await expect(repositoryDetail.locator(".detail-metadata dd").first()).toHaveCSS("font-size", "14px");
  await expect(repositoryDetail).not.toContainText("maintenance.repository-scan");
  await expect(repositoryDetail).not.toContainText("publish-repository-findings");
  const delegatedStep = repositoryDetail.locator(".step-list > li").filter({ hasText: "Classify detected issue" });
  await expect(delegatedStep).toContainText("Completed");
  await expect(delegatedStep).not.toContainText("In progress");
  const childRunsHeading = page.getByRole("heading", { name: "Child runs" });
  await expect(childRunsHeading).toBeVisible();
  const childRunsX = (await childRunsHeading.boundingBox())?.x;
  const stepsX = (await page.getByRole("heading", { name: "Steps", exact: true }).boundingBox())?.x;
  expect(childRunsX).toBe(stepsX);
  await page.getByRole("link", { name: "Classify finding" }).click();
  await expect(page.getByRole("link", { name: "Back to code" })).toBeVisible();
  await page.getByRole("link", { name: "Coordinate remediation" }).click();
  await expect(page.getByRole("link", { name: "Back to classify finding" })).toBeVisible();
  await page.getByRole("link", { name: "Back to classify finding" }).click();
  await page.getByRole("link", { name: "Back to code" }).click();
  await expect(page.getByRole("heading", { name: "Inspect repository" })).toBeVisible();
  await page.goto("/workflows?view=completed&execution=sched-hourly-repository-discovery-2026-09-03T12%3A00%3A00Z");
  await expect(page.getByText("Latest parent run", { exact: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Child runs" })).toHaveCount(0);
  await expect(page.getByText("Repository scans", { exact: true })).toBeVisible();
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
  await page.goto("/configuration/agent");
  await expect(page.getByRole("heading", { name: "Agent runtime" })).toBeVisible();
  await page.screenshot({ path: "test-results/configuration-desktop.png", fullPage: true });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Needs your decision" })).toBeVisible();
  await page.locator(".action-card__header").first().click();
  await expect(page.getByRole("button", { name: "Start remediation" })).toBeVisible();
  await page.screenshot({ path: "test-results/dashboard-mobile.png", fullPage: true });
  await page.goto("/workflows?view=failed");
  await expect(page.locator(".parent-run-table tbody").first()).toHaveCSS("display", "block");
  await page
    .locator(".parent-run-table tbody")
    .filter({ has: page.getByRole("button", { name: /Run scheduled discovery/ }) })
    .getByRole("button", { name: /Run scheduled discovery/ })
    .click();
  await expect(page.getByRole("heading", { name: "Agent results" })).toBeVisible();
  await page.screenshot({ path: "test-results/workflows-history-mobile.png", fullPage: true });
  await page.goto("/workflows?view=in-flight&execution=remediate%3Afinding-discord%3A1");
  await expect(page.getByRole("dialog", { name: "remediation" })).toHaveCSS("width", "390px");
  await page.screenshot({ path: "test-results/workflows-mobile.png", fullPage: true });
  await page.getByRole("link", { name: "Expand run" }).click();
  await expect(page.getByRole("region", { name: "remediation" })).toHaveCSS("position", "static");
  await page.screenshot({ path: "test-results/workflows-expanded-mobile.png", fullPage: true });
});
