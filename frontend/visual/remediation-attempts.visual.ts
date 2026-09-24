import { expect, test } from "@playwright/test";

import type { Execution, ExecutionArtifact, RemediationAttempt } from "@monitor/lib/dashboard-types";

import { dashboard } from "./dashboard-fixture";

test.beforeEach(async ({ page }) => {
  await page.clock.setFixedTime(new Date("2026-09-18T09:12:00Z"));
});

const execution: Execution = {
  id: "remediate:example",
  kind: "remediation",
  repository: "snapcrafters/webkitgtk-sdk",
  status: "succeeded",
  outcome: "pull-request-submitted",
  attempts: 1,
  created_at: "2026-09-17T10:00:00Z",
  started_at: "2026-09-17T10:00:00Z",
  updated_at: "2026-09-17T10:23:00Z",
};

const artifact = (number: number, kind: ExecutionArtifact["kind"]): ExecutionArtifact => {
  let summary: string | undefined;

  if (kind === "agent-log")
    summary =
      number === 3
        ? "The [failed release](https://github.com/snapcrafters/example/actions/runs/123) stopped before dependency installation.\n\nRemove the duplicate patch and use the upstream fix."
        : `Attempt ${number}: guard WebDriverClassic logging references and correct the workflow filter.`;

  return {
    id: `${number}-${kind}`,
    kind,
    label: kind === "patch" ? "Patch" : kind,
    size: 2048,
    created_at: execution.created_at,
    url: `/api/v1/executions/${execution.id}/artifacts/${number}-${kind}`,
    execution_id: execution.id,
    repository: execution.repository,
    summary,
    pr_title: kind === "agent-log" && number === 3 ? "fix(snap): use upstream fs-extra patch" : undefined,
    commits:
      kind === "agent-log" && number === 3
        ? [
            {
              subject: "fix(snap): use upstream fs-extra patch",
              body: "Remove the duplicate patch now that upstream carries the workaround.",
              paths: ["snap/patches/fs-extra+11.3.4.patch", "snap/snapcraft.yaml"],
            },
            {
              subject: "fix(desktop): use icon name in launcher",
              body: "Reference the packaged icon by name.",
              paths: ["snap/gui/example.desktop"],
            },
          ]
        : undefined,
  };
};

const attempts: RemediationAttempt[] = [1, 2, 3].map((number) => ({
  number,
  status: number === 3 ? "passed" : "failed",
  started_at: execution.started_at,
  completed_at: execution.updated_at,
  artifacts: [artifact(number, "patch"), artifact(number, "agent-log"), artifact(number, "validation-log")],
  validation: [
    {
      name: "workflow-validation",
      status: number === 3 ? "passed" : "failed",
      diagnostic: number === 3 ? "All workflow checks passed." : "Unsupported paths filter on workflow_run.",
      logs: [artifact(number, "validation-log")],
    },
  ],
}));

for (const width of [1440, 864, 768, 390]) {
  test(`review remediation attempts at ${width}px`, async ({ page }) => {
    const errors: string[] = [];
    const artifactRequests: string[] = [];

    page.on("pageerror", (error) => errors.push(error.message));
    page.on("console", (message) => {
      if (message.type() === "error") errors.push(message.text());
    });

    let scenario = "success";

    await page.route("**/api/v1/**", (route) => {
      const path = new URL(route.request().url()).pathname;

      if (path.includes("/artifacts/")) {
        artifactRequests.push(path);

        return route.fulfill({
          contentType: "text/plain",
          body: `@@ -1 +1 @@\n-old logging reference\n+guarded logging reference\n${path}\n`,
        });
      }

      const latest: RemediationAttempt = { ...attempts[2] };
      const current = { ...execution };

      if (scenario === "running") {
        latest.status = "validating";
        latest.validation = [];
        latest.completed_at = undefined;
        current.status = "running";
        current.outcome = undefined;
      }

      if (scenario === "failed") {
        latest.status = "failed";
        latest.validation = [{ ...attempts[0].validation[0], logs: [artifact(3, "validation-log")] }];
        current.outcome = "validation-failed";
      }

      const remediations = [{ execution: current, attempts: [...attempts.slice(0, 2), latest] }];
      const allArtifacts = attempts.flatMap((attempt) => attempt.artifacts);

      if (path === "/api/v1/dashboard")
        return route.fulfill({ json: { ...dashboard, executions: [current], action_items: [] } });

      if (path === "/api/v1/executions")
        return route.fulfill({
          json: {
            runs: [
              { root: current, executions: [current], status: "completed", artifacts: allArtifacts, remediations },
            ],
            page: 1,
            page_size: 10,
            has_previous: false,
            has_next: false,
          },
        });

      return route.fulfill({
        json: {
          ...current,
          workflow_name: "maintenance.remediation",
          steps: [],
          artifacts: allArtifacts,
          related_artifacts: [],
          remediations,
        },
      });
    });
    await page.setViewportSize({ width, height: 1000 });
    await page.goto(`/workflows?view=all&execution=${execution.id}`);
    await expect(page.getByRole("heading", { name: "Final result" })).toBeVisible();
    await expect(page.getByText("fix(snap): use upstream fs-extra patch")).toHaveCount(2);
    await expect(page.getByRole("link", { name: "failed release" })).toBeVisible();
    await expect(page.getByText("Commits · 2")).toBeVisible();
    await expect(page.getByLabel("Patch preview")).toContainText("3-patch");
    expect(artifactRequests.every((path) => path.includes("3-patch"))).toBe(true);
    await page.screenshot({
      path: `test-results/remediation-final-${width}.png`,
      fullPage: false,
      animations: "disabled",
    });
    await page.getByText("Earlier attempts · 2").click();
    await page.locator(".attempt-history-item summary").first().click();
    await expect(page.getByText("Earlier attempt · Superseded")).toBeVisible();
    await page.getByRole("link", { name: "Expand run", exact: true }).click();
    await page.getByRole("tab", { name: "Validation", exact: true }).click();
    await expect(page.getByRole("tabpanel")).toContainText("All workflow checks passed.");
    await page.screenshot({
      path: `test-results/remediation-workspace-${width}.png`,
      fullPage: false,
      animations: "disabled",
    });
    await page.getByRole("button", { name: "Attempt 1 Validation failed" }).click();
    await expect(page.getByRole("tabpanel")).toContainText("Unsupported paths filter");
    await expect(page.getByRole("tabpanel")).not.toContainText("3-validation-log");
    await page.getByRole("button", { name: "Back to latest result" }).click();

    for (const state of ["running", "failed"]) {
      scenario = state;
      await page.reload();
      await expect(page.getByRole("heading", { name: "Latest result", exact: true })).toBeVisible();
      await expect(page.getByRole("heading", { name: "Final result", exact: true })).toHaveCount(0);
      await page.getByRole("tab", { name: "Validation", exact: true }).click();
      await page.screenshot({
        path: `test-results/remediation-${state}-${width}.png`,
        fullPage: false,
        animations: "disabled",
      });
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    }

    expect(errors).toEqual([]);
  });
}
