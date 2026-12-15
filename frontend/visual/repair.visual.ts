import { createHash } from "node:crypto";

import { expect } from "@playwright/test";

import type { OperationPhase, PublicEvidence, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { emptyDashboard } from "@monitor/test-dashboard";

import { test } from "./browser";

const bodies = new Map<string, string>();

function file(iteration: number, name: string, kind: PublicEvidence["ref"]["kind"], body: string): PublicEvidence {
  const digest = `sha256:${createHash("sha256").update(body).digest("hex")}`;

  bodies.set(digest, body);

  return {
    event_id: `evt-${iteration}`,
    member: name,
    ref: { kind, name, iteration, size: Buffer.byteLength(body), digest },
  };
}

function session(iteration: number, summary: string): PublicEvidence {
  return file(
    iteration,
    `round-${iteration}-session.json`,
    "session",
    JSON.stringify({
      status: "completed",
      model: "openrouter/z-ai/glm-5.3",
      cost_usd: 0.04,
      validated_for: "remediate",
      result: summary,
      answer: { status: "completed", summary },
      transcript: `Assistant: Working on round ${iteration}.\nTool: read completed\n\tsnap/snapcraft.yaml`,
      transcript_format: "indented-v1",
    }),
  );
}

function phase(run: number, attempt: number, iteration: number): OperationPhase {
  return {
    name: "repair",
    job: "repair",
    iteration,
    status: "success",
    completed_at: emptyDashboard.collected_at,
    run: {
      repository: "clwsgruk/snapforge",
      workflow: "monitor.yaml",
      run_id: run,
      run_attempt: attempt,
      job_id: run * 100 + attempt,
    },
  };
}

const subject = { repository: "snapcrafters/flightgear", finding_id: "finding-desktop" };
const now = emptyDashboard.collected_at;

const prior: SnapshotOperation = {
  id: "op-original",
  kind: "repair",
  label: "Validated",
  status: "succeeded",
  subject,
  created_at: now,
  updated_at: now,
  operator_retry_allowed: false,
  phases: [phase(42, 1, 2), phase(42, 3, 2), phase(42, 2, 2)],
  attempts: [
    { iteration: 1, status: "rejected", failed_validator: "desktop-entry" },
    { iteration: 2, status: "validated" },
  ],
  public_evidence: [session(1, "Replaced the icon."), session(2, "Updated the desktop entry.")],
};

const summary = "Removed the obsolete network patch and changed the desktop icon to use the packaged SVG.";

const revision: SnapshotOperation = {
  ...prior,
  id: "op-revision",
  lineage: { parent_operation_id: prior.id },
  status: "failed",
  label: "Validation failed · 3 of 3 attempts",
  outcome: "validation-exhausted",
  reason: "validation failed: desktop-entry: desktop-file-validate exited with status 1",
  phases: [phase(51, 1, 3), ...prior.phases],
  attempts: [
    ...(prior.attempts ?? []),
    {
      iteration: 3,
      status: "rejected",
      failed_validator: "desktop-entry",
      diagnostic: "desktop-file-validate exited with status 1",
      validations: [
        { name: "github-workflow", status: "passed" },
        { name: "snapcraft-architecture", status: "passed" },
        { name: "snapcraft-native-lxd", status: "passed" },
        { name: "desktop-entry", status: "failed" },
      ],
    },
  ],
  public_evidence: [
    session(3, summary),
    file(3, "round-3-agent.log", "log", "Agent activity"),
    file(3, "round-3-candidate.patch", "patch", "-Icon=old\n+Icon=new"),
    file(3, "round-3-validator-01.log", "log", "github-workflow: passed"),
    file(3, "round-3-validator-04-command-02.log", "log", "desktop-file-validate (exit 1)\nInvalid icon <path>"),
    file(3, "round-3-validator-04-command-01.log", "log", "Check desktop entries (exit 0)"),
    file(3, "round-3-validator-04.log", "log", "desktop-entry: failed\nInvalid icon path"),
  ],
};

test.beforeEach(async ({ context }) => {
  await context.route("**/api/v1/dashboard*", (route) =>
    route.fulfill({ json: { ...emptyDashboard, operations: [revision, prior] } }),
  );
  await context.route("**/api/v1/evidence/**", (route) => {
    const url = new URL(route.request().url());
    const digest = decodeURIComponent(url.pathname.split("/").at(-1) ?? "");
    const body = bodies.get(digest);

    if (!body) throw new Error("Unexpected evidence request");

    expect(url.searchParams.get("revision")).toBe(emptyDashboard.data_sha);
    expect(url.pathname).toContain(
      body.includes("Working on round 1") || body.includes("Working on round 2") ? prior.id : revision.id,
    );

    return route.fulfill({ body, contentType: "text/plain" });
  });
});

test("open an inherited transcript directly from a repair and keep the sidebar", async ({ page }) => {
  await page.goto("/?operation=op-revision");

  const panel = page.getByRole("dialog");
  const timeline = panel.getByRole("list", { name: "Workflow runs, newest first" });

  await expect(panel.getByRole("region", { name: "Summary" })).toContainText(
    "Attempt 2 passed validation. Attempt 3 failed on desktop-entry. 3 of 4 checks passed.",
  );
  await expect(panel.getByRole("region", { name: "Summary" }).getByRole("list")).toHaveCount(0);
  await expect(panel.getByRole("heading", { name: /GitHub Actions/ })).toHaveCount(1);
  await expect(timeline.getByRole("link").first()).toHaveAttribute(
    "href",
    "https://github.com/clwsgruk/snapforge/actions/runs/51/attempts/1",
  );
  await expect(timeline.getByRole("link", { name: /repair job log/ }).first()).toHaveAttribute(
    "href",
    "https://github.com/clwsgruk/snapforge/actions/runs/51/job/5101",
  );
  await expect(timeline.getByRole("link", { name: /Run #/ })).toHaveText([
    /Run #51 · attempt 1/,
    /Run #42 · attempt 3/,
    /Run #42 · attempt 2/,
    /Run #42 · attempt 1/,
  ]);
  await expect(panel.getByRole("region", { name: "Agent usage" })).toContainText("3 sessions");
  await panel.getByText("Attempt 2", { exact: true }).click();

  const files = panel.getByRole("region", { name: "Files for attempt 2" });
  const link = files.getByRole("link", { name: "View full transcript" });
  const original = page.url();
  const transcript = panel.getByRole("region", { name: "Session transcript" });

  await link.click();
  await expect(page).toHaveURL(/\/\?operation=op-revision&transcript=/);
  await expect(panel.getByRole("tab", { name: "Agent runs (3)" })).toHaveAttribute("aria-selected", "true");
  await expect(transcript).toContainText("Working on round 2.");
  await expect(panel.getByRole("heading", { name: "Round 2 · Transcript" })).toBeFocused();
  await page.goBack();
  await expect(page).toHaveURL(original);
  await expect(link).toBeFocused();
  await expect(files).toBeInViewport();
  await page.goForward();
  await expect(transcript).toBeVisible();
  await panel.getByRole("link", { name: "Back to attempt 2" }).click();
  await expect(page).toHaveURL(original);
  await expect(link).toBeFocused();
  await panel
    .getByRole("region", { name: "Files for attempt 3" })
    .getByRole("link", { name: "View full transcript" })
    .click();
  await expect(transcript).toContainText("Working on round 3.");
  await panel.getByRole("tab", { name: "Overview" }).click();
  await expect(page).toHaveURL(original);
  await expect(files).toBeVisible();
});

for (const width of [1440, 864, 390]) {
  test(`review revision and validator output at ${width}px`, { tag: "@design" }, async ({ page }, info) => {
    const logs: string[] = [];

    page.on("request", (request) => {
      if (request.url().includes("/evidence/")) logs.push(request.url());
    });
    await page.setViewportSize({ width, height: 1000 });
    await page.goto("/?operation=op-revision");

    const panel = page.getByRole("dialog");
    const latest = panel.getByRole("region", { name: "Latest repair attempt" });

    await expect(panel.getByRole("region", { name: "Summary" })).toContainText(summary);
    await page.evaluate(() => document.fonts.ready);
    await page.screenshot({ path: info.outputPath(`revision-${width}.png`), animations: "disabled" });
    expect(new Set(logs).size).toBe(3);

    const check = latest.locator("details.validator-row").filter({ hasText: "desktop-entry" });

    await check.locator("summary").press("Enter");
    await expect(check.locator("pre")).toHaveText([
      /Invalid icon path/,
      /Check desktop entries/,
      /Invalid icon <path>/,
    ]);
    expect(new Set(logs).size).toBe(6);
    await check.evaluate((el) => el.scrollIntoView({ block: "center" }));
    expect(await panel.locator(".history-detail__body").evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    await page.screenshot({ path: info.outputPath(`validator-${width}.png`), animations: "disabled" });

    const beforeExpand = logs.length;

    await panel.getByRole("link", { name: "Open full screen" }).click();
    await expect(page.getByText("Invalid icon <path>", { exact: false })).toBeVisible();
    expect(logs).toHaveLength(beforeExpand);
  });
}

for (const width of [1440, 864, 390]) {
  test(`historical repair and workflow timeline at ${width}px`, { tag: "@design" }, async ({ page }, info) => {
    await page.setViewportSize({ width, height: 950 });
    await page.goto(`/?revision=${emptyDashboard.data_sha}`);

    const notice = page.locator(".revision-notice");
    const content = page.getByRole("region", { name: "Repair status" });

    await expect(content).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    expect((await notice.boundingBox())?.width).toBe((await content.boundingBox())?.width);
    await expect(page.getByText(/Snapshot actions require/)).toHaveCount(0);
    await page.screenshot({ path: info.outputPath(`historical-${width}.png`), animations: "disabled" });
    await page.getByRole("link", { name: "View repair evidence" }).click();

    const panel = page.getByRole("dialog");
    const timeline = panel.getByRole("list", { name: "Workflow runs, newest first" });

    await timeline.scrollIntoViewIfNeeded();
    await expect(timeline).toBeInViewport();
    await page.screenshot({ path: info.outputPath(`timeline-${width}.png`), animations: "disabled" });
    await panel.getByText("Attempt 2", { exact: true }).click();

    const files = panel.getByRole("region", { name: "Files for attempt 2" });

    await files.getByRole("link", { name: "View full transcript" }).click();
    await expect(panel.getByRole("region", { name: "Session transcript" })).toBeInViewport();
    await expect(page).toHaveURL(new RegExp(`revision=${emptyDashboard.data_sha}`));
    await page.screenshot({ path: info.outputPath(`transcript-${width}.png`), animations: "disabled" });
    await panel.getByRole("link", { name: "Open full screen" }).click();
    await expect(page.getByRole("region", { name: "Session transcript" })).toContainText("Working on round 2.");
    await page.getByRole("link", { name: "Collapse to fly-out" }).click();
    await expect(panel.getByRole("region", { name: "Session transcript" })).toBeVisible();
    await page.goBack();
    await expect(files).toBeInViewport();
  });
}
