import { createHash } from "node:crypto";

import { expect } from "@playwright/test";

import type { PublicEvidence, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { emptyDashboard } from "@monitor/test-dashboard";

import { test } from "./browser";
import { reviewHistoryRow } from "./history-detail-journey";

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
  transcript: [
    "Assistant: Checking the desktop entry.\n\tTool: quoted line.",
    "Tool: read completed\n\t/workspace/snap/snapcraft.yaml",
    "Tool: read completed\n\t/workspace/desktop/application.desktop",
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
    evidence("round-1-prompt.txt", 1, "Repair the desktop entry."),
    evidence("round-1-session.json", 1, JSON.stringify(repaired)),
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
  await expect(page.getByText("3 agent runs")).toBeVisible();
  expect(requests).toHaveLength(0);

  const table = page.getByRole("table", { name: "Agent runs" });
  const first = table.getByRole("button", { name: /Open Classification · Job 482716 for/ });

  await first.focus();
  await page.keyboard.press("Enter");

  const panel = page.getByRole("dialog");

  await expect(panel.getByText("Not reported")).toBeVisible();
  await expect(panel.getByRole("heading", { name: "Classification · Job 482716" })).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(first).toBeFocused();

  await table.getByRole("button", { name: /Job 482716 · Retry/ }).click();
  await expect(panel.getByText(classified.model)).toBeVisible();
  await expect(panel.getByText("$0.00245")).toBeVisible();
  await expect(panel.getByText(classified.result)).toBeVisible();
  await expect(panel.getByRole("list", { name: "Session events" }).getByRole("listitem")).toHaveText([
    "AssistantI checked the package index.",
    "Toolread completed",
  ]);
  await panel.getByText(/System and user prompt/).click();
  await expect(panel.getByText(prompt)).toBeVisible();
  await panel.getByRole("button", { name: "Close agent run details" }).click();

  await page.getByRole("link", { name: "Repair", exact: true }).click();
  await expect(table.getByRole("button")).toHaveCount(1);
  await table.getByRole("cell", { name: "audacity snapcrafters", exact: true }).click();
  await panel.locator(".session-tool summary").click();

  const requestsBeforeExpansion = requests.length;

  await panel.getByRole("link", { name: "Open full screen" }).click();
  await expect(table).toHaveCount(0);
  await expect(page.getByText(repaired.model)).toBeVisible();
  await expect(page.getByText("$0.037")).toBeVisible();

  const turns = page.getByRole("list", { name: "Session events" }).locator(":scope > li");

  await expect(turns).toHaveCount(3);
  await expect(turns.nth(1)).toContainText("read completed × 2");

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
  await expect(page.getByText(repaired.result)).toBeVisible();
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
  await page.getByRole("button", { name: "Next page" }).click();
  await expect(table.getByRole("button")).toHaveCount(1);
  await table.getByRole("button", { name: /Job 26 for/ }).click();
  await expect(page.getByRole("dialog").getByText("$0", { exact: true })).toBeVisible();
  await page.goBack();
  await expect(table.getByRole("button", { name: /Job 26 for/ })).toBeVisible();
});

for (const width of [1440, 864, 390]) {
  test(`inspect agent runs at ${width}px`, { tag: "@design" }, async ({ page }, info) => {
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/agent-runs");

    const row = page.getByRole("button", { name: /Open Repair · Round 1/ });

    await expect(row).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    await page.screenshot({ path: info.outputPath("agent-runs.png"), animations: "disabled" });
    await reviewHistoryRow(page, row, info, "agent-run");
    await row.click();

    const panel = page.getByRole("dialog");

    await expect(panel.getByRole("list", { name: "Session events" })).toBeVisible();
    await panel.locator(".session-tool summary").click();
    expect(await panel.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    await page.screenshot({ path: info.outputPath("agent-session.png"), animations: "disabled" });
  });
}
