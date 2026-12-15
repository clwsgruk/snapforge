import { createHash } from "node:crypto";

import { expect } from "@playwright/test";

import type { ActionEvent, PublicEvidence, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { emptyDashboard } from "@monitor/test-dashboard";

import { test } from "./browser";
import { captureHistoryRow, reviewHistoryRow, scrollHistoryList } from "./history-detail-journey";

const content = new Map<string, string>();

const evidence = (name: string, iteration: number, body: string): PublicEvidence => {
  const digest = `sha256:${createHash("sha256").update(body).digest("hex")}`;

  content.set(digest, body);

  return {
    event_id: "evt-test",
    member: `public/${name}`,
    ref: {
      name,
      iteration,
      digest,
      kind: name.endsWith(".json") ? "session" : "prompt",
      size: Buffer.byteLength(body),
    },
  };
};

const job = "job-482716";
const prompt = "Inspect the failed Snapcraft build.";

const classified = {
  model: "openrouter/z-ai/glm-5.3-flash",
  cost_usd: 0.00245,
  status: "completed",
  result: "Transient package fetch failure.",
  transcript: "Assistant: I checked the package index.\nTool: read completed",
};

const repaired = {
  model: "openrouter/z-ai/glm-5.3",
  cost_usd: 0.037,
  status: "completed",
  result: "Updated the desktop entry path.",
  transcript_format: "indented-v1",
  patches: [
    {
      call: 4,
      file: "snap/snapcraft.yaml",
      diff: "@@ -21,2 +21,2 @@\n   desktop: application.desktop\n-  command: bin/old-launcher\n+  command: bin/launcher\n",
    },
  ],
  transcript: [
    "Assistant: Checking the desktop entry.\n\tTool: quoted line.",
    "Tool: read completed\n\t/workspace/snap/snapcraft.yaml",
    "Tool: read completed\n\t/workspace/desktop/application.desktop",
    "Tool: shell completed\n\tgit diff --check",
    "Tool: edit completed\n\t/workspace/snap/snapcraft.yaml",
    'Assistant: {"summary":"Updated the path.\\nChecked the entry.","verification":["desktop-file-validate"]}',
  ].join("\n"),
};

const operation = (kind: "classify" | "repair", files: PublicEvidence[]): SnapshotOperation => ({
  kind,
  id: `op-${kind}`,
  label: "Completed",
  status: "succeeded",
  created_at: emptyDashboard.collected_at,
  updated_at: emptyDashboard.collected_at,
  operator_retry_allowed: false,
  phases: [],
  subject: { repository: "snapcrafters/audacity" },
  public_evidence: files,
});

const repairAnswer = {
  status: "completed",
  summary: repaired.result,
  verification: ["desktop-file-validate"],
  pr_title: "Correct desktop entry",
  commits: [{ subject: "Correct desktop entry", body: "Use the installed path.", paths: ["snap/snapcraft.yaml"] }],
};

const repairPrompt =
  'Repair the desktop entry.\n\nRESULT JSON SCHEMA:\n{"type":"object","title":"Repair result"}\nTASK JSON:\n{"repository":"snapcrafters/audacity","context":["Missing desktop entry"],"guidance":"Check the installed path."}';

const operations = [
  operation("classify", [
    evidence(`${job}-prompt.txt`, 0, prompt),
    evidence(
      `${job}-session.json`,
      0,
      JSON.stringify({
        ...classified,
        cost_usd: null,
        status: "retried",
        result: "The classifier answer required a format retry.",
        transcript: "Retry after invalid classifier JSON.",
      }),
    ),
    evidence(`${job}-retry-session.json`, 0, JSON.stringify(classified)),
  ]),
  operation("repair", [
    evidence("round-1-prompt.txt", 1, repairPrompt),
    evidence(
      "round-1-session.json",
      1,
      JSON.stringify({ ...repaired, validated_for: "remediate", answer: repairAnswer }),
    ),
  ]),
];

test.beforeEach(async ({ page }) => {
  await page.clock.setFixedTime(new Date("2026-11-30T12:05:00Z"));
  await page.route("**/api/v1/dashboard*", (route) => route.fulfill({ json: { ...emptyDashboard, operations } }));
  await page.route("**/api/v1/evidence/**", (route) => {
    const url = new URL(route.request().url());
    const body = content.get(decodeURIComponent(url.pathname.split("/").at(-1) ?? ""));

    expect(url.searchParams.get("revision")).toBe(emptyDashboard.data_sha);

    if (!body) throw new Error("Unknown session evidence");

    return route.fulfill({ body, contentType: "text/plain" });
  });
});

test("inspect each agent session from the sidebar", async ({ page }) => {
  const requests: string[] = [];

  page.on("request", (request) => {
    if (request.url().includes("/evidence/")) requests.push(request.url());
  });

  await page.goto("/");
  await page.getByRole("link", { name: "Agent Runs", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Agent Runs", exact: true })).toBeVisible();

  const pager = page.getByRole("navigation", { name: "Agent run pages" });

  await expect(pager.getByText("3 agent runs")).toBeVisible();
  await expect(pager.getByRole("combobox")).toHaveValue("1");
  await expect(pager.getByRole("combobox")).toBeDisabled();
  await expect(pager.getByRole("button", { name: "Previous page" })).toBeDisabled();
  await expect(pager.getByRole("button", { name: "Next page" })).toBeDisabled();
  expect(requests).toHaveLength(0);

  const table = page.getByRole("table", { name: "Agent runs" });
  const first = table.getByRole("button", { name: /Open Classification · Job 482716 for/ });

  await first.focus();
  await page.keyboard.press("Enter");

  const panel = page.getByRole("dialog");

  await expect(panel.getByText("Not reported")).toBeVisible();
  await expect(panel.getByRole("heading", { name: "Classification · Initial" })).toBeFocused();
  await expect(panel.locator("header")).toContainText("Job 482716");
  await page.keyboard.press("Escape");
  await expect(first).toBeFocused();

  await table.getByRole("button", { name: /Job 482716 · Retry/ }).click();
  await expect(panel.getByText("z-ai/glm-5.3-flash", { exact: true })).toBeVisible();
  await expect(panel.getByText("$0.00245")).toBeVisible();
  await expect(panel.getByRole("tabpanel", { name: "Review" }).getByText(classified.result)).toBeVisible();
  await panel.getByRole("tab", { name: "Transcript" }).click();
  await expect(panel.getByRole("list", { name: "Session events" }).getByRole("listitem")).toHaveText([
    "AssistantI checked the package index.",
    "Read filecompletedArguments unavailable in this record.",
  ]);
  await panel.getByRole("tab", { name: "Review" }).click();
  await panel.getByRole("button", { name: "Task JSON" }).click();
  await expect(panel.getByText(prompt)).toBeVisible();
  await panel.getByRole("button", { name: "Close agent run details" }).click();

  await page.getByRole("link", { name: "Repair", exact: true }).click();
  await expect(table.getByRole("button")).toHaveCount(1);
  await table.getByRole("cell", { name: "audacity snapcrafters", exact: true }).click();
  await panel.getByRole("tab", { name: "Transcript" }).click();
  await panel.locator("details.session-tool > summary").click();

  const requestsBeforeExpansion = requests.length;

  await panel.getByRole("link", { name: "Open full screen" }).click();
  await expect(table).toHaveCount(0);

  const turns = page.getByRole("list", { name: "Session events" }).locator(":scope > li");

  await expect(turns).toHaveCount(5);
  await expect(turns.nth(1)).toContainText("Read file2 callscompleted");

  expect(requests).toHaveLength(requestsBeforeExpansion);
  await expect(page.getByRole("list", { name: "Tool call details" }).getByRole("listitem")).toHaveText([
    "/workspace/snap/snapcraft.yaml",
    "/workspace/desktop/application.desktop",
  ]);
  await expect(turns.last().getByText("Updated the path. Checked the entry.")).toHaveText(
    "Updated the path.\nChecked the entry.",
    { useInnerText: false },
  );
  await expect(turns.last().getByText("• desktop-file-validate")).toBeVisible();
  await page.getByRole("tab", { name: "Review" }).click();
  await expect(page.getByText("z-ai/glm-5.3", { exact: true })).toBeVisible();
  await expect(page.getByText("$0.037")).toBeVisible();
  await expect(
    page.getByRole("tabpanel", { name: "Review" }).getByText(repaired.result, { exact: true }),
  ).toBeVisible();
  await page.locator("summary").filter({ hasText: "Repair operation" }).click();
  await page.getByRole("link", { name: "View owning operation" }).click();
  await expect(page.getByRole("dialog", { name: "Repair operation" })).toBeVisible();
  await page.getByRole("link", { name: "Return to agent session" }).click();
  await expect(panel.getByRole("heading", { name: "Repair · Round 1" })).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(table.getByRole("button")).toBeFocused();
  await expect(page).toHaveURL(/agent-runs\?kind=repair$/);
});

test("paginate independent jobs even when their session contents match", async ({ page }) => {
  const files = Array.from({ length: 26 }, (_, i) => [
    evidence(`job-${i + 1}-prompt.txt`, 0, prompt),
    evidence(`job-${i + 1}-session.json`, 0, JSON.stringify({ ...classified, cost_usd: 0 })),
  ]).flat();

  await page.route("**/api/v1/dashboard*", (route) =>
    route.fulfill({ json: { ...emptyDashboard, operations: [operation("classify", files)] } }),
  );
  await page.goto("/agent-runs");

  const table = page.getByRole("table", { name: "Agent runs" });

  await expect(table.getByRole("button")).toHaveCount(25);
  await scrollHistoryList(page);
  await page.getByRole("button", { name: "Filters", exact: true }).press("Space");
  await page.getByRole("combobox", { name: "Repository", exact: true }).selectOption("snapcrafters/audacity");

  const filterToggle = page.getByRole("button", { name: "Filters (1)" });

  await filterToggle.press("Enter");
  await expect(filterToggle).toHaveAttribute("aria-expanded", "false");
  await page.getByRole("link", { name: "Classification", exact: true }).click();
  await page.getByRole("button", { name: "Next page" }).click();
  await expect(page).toHaveURL(/kind=classify&repository=snapcrafters%2Faudacity&page=2$/);
  await expect(table.getByRole("button")).toHaveCount(1);
  await table.getByRole("button", { name: /Job 26 for/ }).click();
  await expect(page.getByRole("dialog").getByText("$0", { exact: true })).toBeVisible();
  await page.goBack();
  await expect(table.getByRole("button", { name: /Job 26 for/ })).toBeVisible();
});

test("compare session and audit cards inline without replacing the operation", async ({ page }) => {
  const owner = operations[0];

  const events = ["first", "second"].map((id): ActionEvent => ({
    id,
    occurred_at: emptyDashboard.collected_at,
    action: "requested-scan",
    actor_identity: "operator",
    actor_type: "operator",
    execution_id: owner.id,
    repository: "snapcrafters/audacity",
  }));

  await page.route("**/api/v1/dashboard*", (route) =>
    route.fulfill({ json: { ...emptyDashboard, operations: [{ ...owner, audit_events: events }] } }),
  );
  await page.goto("/workflows?operation=op-classify");

  const url = page.url();
  const panel = page.getByRole("dialog");
  const cards = panel.getByRole("tabpanel", { name: "Overview" }).locator(".review-card");

  await expect(cards).toHaveCount(2);

  for (const card of await cards.all()) await card.locator("summary").first().click();
  await expect(panel.locator(".review-card[open]")).toHaveCount(2);
  await expect(cards.first().getByText("Event ID")).toBeVisible();
  await expect(cards.last().getByText("Event ID")).toBeVisible();
  await panel.getByRole("tab", { name: "Agent runs (2)" }).click();

  const runs = panel.getByRole("tabpanel", { name: "Agent runs (2)" });
  const summaries = runs.locator(".review-card > summary");

  await summaries.first().focus();
  await page.keyboard.press("Enter");
  await summaries.last().click();
  await expect(runs.locator(".review-card[open]")).toHaveCount(2);
  await expect(runs.getByText("The classifier answer required a format retry.")).toBeVisible();
  await expect(runs.getByRole("paragraph").filter({ hasText: classified.result })).toBeVisible();
  await expect(runs.getByText("Cost reported for 1 of 2 sessions.")).toBeVisible();
  await summaries.first().click();
  await expect(runs.getByRole("paragraph").filter({ hasText: classified.result })).toBeVisible();
  await panel.getByRole("tab", { name: "Overview" }).click();
  await expect(panel.getByRole("tabpanel", { name: "Overview" }).locator(".review-card[open]")).toHaveCount(2);
  await expect(page).toHaveURL(url);
});

test("keyboard navigation through agent run details", async ({ page }) => {
  await page.goto("/agent-runs");

  const table = page.getByRole("table", { name: "Agent runs" });

  await reviewHistoryRow(page, table, table.getByRole("button", { name: /Open Repair · Round 1/ }));
});

for (const width of [1440, 864, 390]) {
  test(`inspect agent runs at ${width}px`, { tag: "@design" }, async ({ page }, info) => {
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/agent-runs");

    const row = page.getByRole("button", { name: /Open Repair · Round 1/ });

    await expect(row).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    await page.screenshot({ path: info.outputPath("agent-runs.png"), animations: "disabled" });
    await captureHistoryRow(page, row, info, "agent-run");
    await page.getByRole("link", { name: "Collapse to fly-out" }).click();

    const panel = page.getByRole("dialog");

    await panel.getByRole("button", { name: "Matches repair schema" }).click();
    await expect(panel.getByLabel("JSON Schema")).toBeVisible();
    await expect(panel.getByLabel("Task JSON").locator(".json-line--focus").first()).toBeVisible();
    await panel.getByRole("button", { name: "Returned JSON" }).click();
    await expect(panel.getByLabel("Returned JSON")).toContainText("desktop-file-validate");
    expect(await panel.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    await page.screenshot({ path: info.outputPath("session-answer.png"), animations: "disabled" });
    await panel.getByRole("tab", { name: "Transcript" }).click();
    await expect(panel.getByRole("list", { name: "Session events" })).toBeVisible();
    await panel.locator("details.session-tool > summary").click();
    await panel.getByText("View diff", { exact: false }).click();
    await expect(panel.getByLabel("Diff for snap/snapcraft.yaml")).toContainText("+  command: bin/launcher");
    await expect(panel.getByText("git diff --check", { exact: true })).toBeVisible();
    await panel.getByLabel("Messages only").check();
    await expect(panel.getByLabel("Session events").getByRole("listitem")).toHaveCount(2);
    await panel.getByLabel("Messages only").uncheck();
    await expect(panel.getByLabel("Diff for snap/snapcraft.yaml")).toBeVisible();
    expect(await panel.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    await page.screenshot({ path: info.outputPath("agent-session.png"), animations: "disabled" });
    await panel.getByRole("link", { name: "Open full screen" }).click();
    await expect(page.getByLabel("Diff for snap/snapcraft.yaml")).toBeVisible();
    await page.screenshot({ path: info.outputPath("agent-session-expanded.png"), animations: "disabled" });
  });
}
