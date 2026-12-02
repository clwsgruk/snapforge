import { expect, test } from "@playwright/test";

import type { SnapshotOperation } from "@monitor/lib/dashboard-types";

import { fixtureOperations, operationDashboard } from "./operations-fixture";

const exhausted = fixtureOperations.find((operation) => operation.id === "op-repair-audacity-2");

if (!exhausted) throw new Error("The exhausted repair fixture is required");

test.beforeEach(async ({ page }) => {
  await page.clock.setFixedTime(new Date("2026-11-30T12:05:00Z"));
});

for (const width of [1440, 864, 768, 390]) {
  test(`review repair lineage, attempts and Actions evidence at ${width}px`, async ({ page }) => {
    const errors: string[] = [];

    page.on("pageerror", (error) => errors.push(error.message));
    page.on("console", (message) => {
      if (message.type() === "error") errors.push(message.text());
    });
    await page.route("**/api/v1/dashboard", (route) => route.fulfill({ json: operationDashboard }));
    await page.setViewportSize({ width, height: 1000 });
    await page.goto("/workflows?view=failed&operation=op-repair-audacity-2");

    const detail = page.getByRole("dialog", { name: "Repair operation" });

    await expect(detail).toBeVisible();
    await expect(detail.getByText("Validation failed · 3 of 3 attempts", { exact: true }).first()).toBeVisible();
    await expect(detail.getByText("Operator retry allowed", { exact: true })).toBeVisible();
    await expect(
      detail.getByRole("link", { name: "Repair · Time budget exhausted · 2 of 3 attempts" }),
    ).toHaveAttribute("href", "/workflows?view=failed&operation=op-repair-audacity-1");
    expect(
      await detail
        .getByRole("link", { name: /Download artifact \(GitHub sign-in required\)/ })
        .evaluateAll((links) =>
          links.some(
            (link) =>
              link.getAttribute("href") === "https://github.com/clwsgruk/snapforge/actions/runs/17004/artifacts/99007",
          ),
        ),
    ).toBe(true);
    await page.evaluate(() => document.fonts.ready);
    await page.screenshot({
      path: `test-results/operations-exhausted-flyout-${width}.png`,
      fullPage: false,
      animations: "disabled",
    });

    await detail.getByText("Attempt 1", { exact: true }).click();
    await expect(detail.getByText("Stage package not found: libportaudio2", { exact: true })).toBeVisible();
    expect(
      await detail
        .getByRole("link", { name: /Open Actions job/ })
        .evaluateAll((links) => links.some((link) => link.getAttribute("href")?.endsWith("/17004/job/88301"))),
    ).toBe(true);

    await detail.getByRole("link", { name: "Expand operation" }).click();

    const expanded = page.getByRole("region", { name: "Repair operation" });

    await expect(expanded).toBeVisible();
    await expect(page.getByRole("heading", { name: "Operation history" })).toHaveCount(0);
    await expect(page).toHaveURL(/\/workflows\/operations\/op-repair-audacity-2\?view=failed$/);
    await page.evaluate(() => document.fonts.ready);
    await page.screenshot({
      path: `test-results/operations-exhausted-expanded-${width}.png`,
      fullPage: false,
      animations: "disabled",
    });
    await expanded.getByRole("link", { name: "Repair · Time budget exhausted · 2 of 3 attempts" }).click();
    await expect(page.getByText("Time budget exhausted · 2 of 3 attempts", { exact: true }).first()).toBeVisible();
    await expect(page).toHaveURL(/\/workflows\/operations\/op-repair-audacity-1\?view=failed$/);
    await page
      .locator(".operation-detail")
      .evaluate((element) => Promise.all(element.getAnimations().map((animation) => animation.finished)));
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    expect(errors).toEqual([]);
  });
}

for (const width of [1440, 390]) {
  test(`show unknown and reconciliation operations with run links at ${width}px`, async ({ page }) => {
    const unknown: SnapshotOperation = {
      ...exhausted,
      id: "op-unknown",
      status: "unknown",
      outcome: "outcome-unknown",
      label: "",
      reason: "The sweep found no recoverable result envelope.",
      attempts: [],
      budget: undefined,
      evidence: [],
    };

    const reconciling: SnapshotOperation = {
      ...exhausted,
      id: "op-reconciling",
      status: "running",
      outcome: undefined,
      label: "",
      reason: "Publication is overdue; awaiting reconciliation.",
      attempts: [],
      budget: undefined,
      evidence: [],
    };

    await page.route("**/api/v1/dashboard", (route) =>
      route.fulfill({ json: { ...operationDashboard, operations: [unknown, reconciling] } }),
    );
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/workflows?view=unknown&operation=op-unknown");
    await expect(page.getByText("Outcome unknown", { exact: true }).first()).toBeVisible();
    await expect(page.getByRole("link", { name: /Open Actions run/ })).toHaveAttribute(
      "href",
      "https://github.com/clwsgruk/snapforge/actions/runs/17004/attempts/1",
    );
    await page.evaluate(() => document.fonts.ready);
    await page.screenshot({
      path: `test-results/operations-unknown-${width}.png`,
      fullPage: false,
      animations: "disabled",
    });

    await page.goto("/workflows?view=in-flight&operation=op-reconciling");
    await expect(page.getByText("Running", { exact: true }).first()).toBeVisible();
    await expect(page.getByRole("link", { name: /Open Actions run/ })).toBeVisible();
    await page
      .locator(".operation-detail")
      .evaluate((element) => Promise.all(element.getAnimations().map((animation) => animation.finished)));
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  });
}

for (const width of [1440, 390]) {
  test(`read the durable patch and staged comparison at ${width}px`, async ({ page }) => {
    const patch = "diff --git a/README.md b/README.md\n+<script>example()</script>\n+" + "long line".repeat(45);
    const compare = "https://github.com/clwsgruk/audacity/compare/abc123...def456";

    const repair: SnapshotOperation = {
      ...exhausted,
      id: "op-durable-repair",
      status: "succeeded",
      outcome: "validated",
      label: "Validated",
      reason: "All validators passed",
      receipts: [
        { effect: "staging", repository: "clwsgruk/audacity", url: compare, recorded_at: "2026-11-30T12:00:00Z" },
      ],
      public_evidence: [
        {
          event_id: "evt-validated",
          member: "candidate.patch",
          ref: { kind: "patch", name: "candidate.patch", iteration: 3, size: patch.length, digest: "sha256:fixture" },
        },
      ],
    };

    await page.route("**/api/v1/dashboard", (route) =>
      route.fulfill({ json: { ...operationDashboard, operations: [repair] } }),
    );
    await page.route("**/api/v1/evidence/**", (route) => route.fulfill({ body: patch, contentType: "text/plain" }));
    await page.setViewportSize({ width, height: 1000 });
    await page.goto("/workflows/operations/op-durable-repair");

    const detail = page.getByRole("region", { name: "Repair operation" });

    await expect(detail.getByText("Staged for operator review")).toBeVisible();
    await expect(detail.getByRole("link", { name: /View staged diff/ })).toHaveAttribute("href", compare);
    await detail.getByText(/Round 3 · Patch/).click();
    await expect(detail.locator(".operation-public-evidence pre")).toContainText("<script>example()</script>");
    await expect(detail.locator(".operation-public-evidence script")).toHaveCount(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await page.evaluate(() => document.fonts.ready);
    await page.screenshot({ path: `test-results/durable-repair-${width}.png`, animations: "disabled" });
  });
}
