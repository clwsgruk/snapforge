import { createHash } from "node:crypto";

import { expect } from "@playwright/test";

import type { SnapshotOperation } from "@monitor/lib/dashboard-types";

import { test } from "./browser";
import { dashboard } from "./dashboard-fixture";

const exhausted = dashboard.operations.find((operation) => operation.id === "op-repair-audacity-2");

if (!exhausted) throw new Error("The exhausted repair fixture is required");

const patch = [
  "diff --git a/snap/snapcraft.yaml b/snap/snapcraft.yaml",
  "--- a/snap/snapcraft.yaml",
  "+++ b/snap/snapcraft.yaml",
  "@@ -12,3 +12,3 @@ apps:",
  "   audacity:",
  "-    command: audacity",
  "+    command: bin/audacity",
  "     plugs: [audio-playback]",
  "diff --git a/README.md b/README.md",
  "--- a/README.md",
  "+++ b/README.md",
  "@@ -1 +1,42 @@",
  "-Old example",
  "+<script>example()</script>",
  "+" + "long line".repeat(45),
  "+New example\n".repeat(40),
].join("\n");

const patchBytes = Buffer.from(patch, "utf8");
const patchDigest = `sha256:${createHash("sha256").update(patchBytes).digest("hex")}`;
const compare = `https://github.com/clwsgruk/audacity/compare/${"a".repeat(40)}...${"b".repeat(40)}`;

const validatedRepair: SnapshotOperation = {
  ...exhausted,
  id: "op-durable-repair",
  status: "succeeded",
  outcome: "validated",
  label: "Validated",
  reason: "All validators passed",
  attempts: [
    { iteration: 1, status: "rejected", failed_validator: "desktop-entry" },
    { iteration: 2, status: "rejected", failed_validator: "snapcraft-native-lxd" },
    {
      iteration: 3,
      status: "validated",
      diagnostic: "All validators passed",
      validations: [{ name: "snapcraft-native-lxd", status: "passed" }],
    },
  ],
  evidence: [],
  receipts: [{ effect: "staging", repository: "clwsgruk/audacity", url: compare, recorded_at: "2026-11-30T12:00:00Z" }],
  public_evidence: [
    ...[1, 2, 3].map((iteration) => ({
      event_id: "evt-validated",
      member: `round-${iteration}-agent.log`,
      ref: {
        kind: "log" as const,
        name: `round-${iteration}-agent.log`,
        iteration,
        size: 184,
        digest: "sha256:log",
      },
    })),
    {
      event_id: "evt-validated",
      member: "evidence/validator-01-command-01.log",
      ref: { kind: "log", name: "validator-01-command-01.log", iteration: 3, size: 82, digest: "sha256:command" },
    },
    {
      event_id: "evt-validated",
      member: "candidate.patch",
      ref: { kind: "patch", name: "candidate.patch", iteration: 3, size: patchBytes.length, digest: patchDigest },
    },
  ],
};

test.describe("operation design captures", { tag: "@design" }, () => {
  test.beforeEach(async ({ page }) => {
    await page.clock.setFixedTime(new Date("2026-11-30T12:05:00Z"));
  });

  for (const width of [1440, 864, 768, 390]) {
    test(`review repair lineage, attempts and Actions evidence at ${width}px`, async ({ page }, testInfo) => {
      await page.route("**/api/v1/dashboard", (route) => route.fulfill({ json: dashboard }));
      await page.setViewportSize({ width, height: 1000 });
      await page.goto("/workflows?view=failed&operation=op-repair-audacity-2");

      const detail = page.getByRole("dialog", { name: "Repair operation" });

      await expect(detail).toBeVisible();
      await page.evaluate(() => document.fonts.ready);
      await page.screenshot({
        path: testInfo.outputPath(`operations-exhausted-flyout-${width}.png`),
        fullPage: false,
        animations: "disabled",
      });

      await detail.getByText("Attempt 1", { exact: true }).click();
      await expect(detail.getByText("Stage package not found: libportaudio2", { exact: true })).toBeVisible();
      await detail.getByRole("link", { name: "Open full screen" }).click();

      const expanded = page.getByRole("region", { name: "Repair operation" });

      await expect(expanded).toBeVisible();
      await expect(page.getByRole("table", { name: "Operations" })).toHaveCount(0);
      await expect(page).toHaveURL(/\/workflows\/operations\/op-repair-audacity-2\?view=failed$/);
      await page.evaluate(() => document.fonts.ready);
      await page.screenshot({
        path: testInfo.outputPath(`operations-exhausted-expanded-${width}.png`),
        fullPage: false,
        animations: "disabled",
      });
    });
  }

  for (const width of [1440, 390]) {
    test(`show unknown and reconciliation operations with run links at ${width}px`, async ({ page }, testInfo) => {
      const unknown: SnapshotOperation = {
        ...exhausted,
        id: "op-unknown",
        status: "unknown",
        outcome: "outcome-unknown",
        label: "Outcome unknown",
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
        label: "Running",
        reason: "Publication is overdue; awaiting reconciliation.",
        attempts: [],
        budget: undefined,
        evidence: [],
      };

      await page.route("**/api/v1/dashboard", (route) =>
        route.fulfill({ json: { ...dashboard, operations: [unknown, reconciling] } }),
      );
      await page.setViewportSize({ width, height: 900 });
      await page.goto("/workflows?view=unknown&operation=op-unknown");
      await expect(page.getByRole("heading", { name: "Outcome unknown" })).toBeVisible();
      await expect(page.getByRole("link", { name: /Run #17004 · attempt 1/ })).toHaveAttribute(
        "href",
        "https://github.com/clwsgruk/snapforge/actions/runs/17004/attempts/1",
      );
      await page.evaluate(() => document.fonts.ready);
      await page.screenshot({
        path: testInfo.outputPath(`operations-unknown-${width}.png`),
        fullPage: false,
        animations: "disabled",
      });

      await page.goto("/workflows?view=in-flight&operation=op-reconciling");
      await expect(page.getByRole("heading", { name: "Running" })).toBeVisible();
      await expect(page.getByRole("link", { name: /Run #17004 · attempt 1/ })).toBeVisible();
      await page
        .locator(".history-detail")
        .evaluate((element) => Promise.all(element.getAnimations().map((animation) => animation.finished)));
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    });
  }

  for (const width of [1440, 864, 390]) {
    test(`read the durable patch and staged comparison at ${width}px`, async ({ page }, testInfo) => {
      await page.route("**/api/v1/dashboard", (route) =>
        route.fulfill({ json: { ...dashboard, operations: [validatedRepair] } }),
      );
      await page.route(
        `**/api/v1/evidence/${encodeURIComponent(validatedRepair.id)}/${encodeURIComponent(patchDigest)}?revision=${dashboard.data_sha}`,
        (route) => route.fulfill({ body: patchBytes, contentType: "text/plain" }),
      );
      await page.setViewportSize({ width, height: 1000 });
      await page.goto("/");
      await page
        .getByRole("region", { name: "Repair status" })
        .getByRole("link", { name: "View repair evidence" })
        .click();

      const flyout = page.getByRole("dialog", { name: "Repair operation" });

      const files = flyout.getByRole("region", { name: "Files for attempt 3" });

      const validators = flyout.getByRole("region", { name: "Validators for attempt 3" });

      await expect(validators.getByText("snapcraft-native-lxd")).toBeVisible();
      await files.getByTitle("candidate.patch").press("Enter");

      const preview = files.locator("pre");

      await expect(preview).toContainText("<script>example()</script>");
      await preview.focus();
      await expect(preview).toBeFocused();
      expect(await preview.evaluate((el) => el.scrollHeight > el.clientHeight && el.scrollWidth > el.clientWidth)).toBe(
        true,
      );
      expect(await flyout.locator(".history-detail__body").evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(
        true,
      );
      await preview.evaluate((el) => el.scrollIntoView({ block: "center" }));
      await page.screenshot({ path: testInfo.outputPath(`patch-flyout-${width}.png`), animations: "disabled" });
      await flyout.getByRole("link", { name: "Open full screen" }).click();

      const detail = page.getByRole("region", { name: "Repair operation" });

      await expect(detail.getByText("Staged for operator review")).toBeVisible();
      await expect(detail.getByRole("link", { name: /View staged diff/ })).toHaveAttribute("href", compare);
      await expect(detail.locator(".diff-add").first()).toContainText("+    command: bin/audacity");
      await expect(detail.locator(".operation-public-evidence pre")).toContainText("<script>example()</script>");
      await expect(detail.locator(".operation-public-evidence script")).toHaveCount(0);

      const patchText = detail.locator(".operation-public-evidence pre");

      expect(await patchText.evaluate((pre) => pre.scrollWidth > pre.clientWidth)).toBe(true);

      const detailBody = detail.locator(".history-detail__body");

      expect(
        await detailBody.evaluate(
          (body) => body.getBoundingClientRect().right <= innerWidth && body.scrollWidth === body.clientWidth,
        ),
      ).toBe(true);
      await patchText.scrollIntoViewIfNeeded();
      await page.evaluate(() => document.fonts.ready);
      await page.screenshot({ path: testInfo.outputPath(`durable-repair-${width}.png`), animations: "disabled" });
    });
  }
});

test("read a failed job’s recorded prompt from its classification operation", async ({ page }) => {
  const text = "Classify only the supplied failed job.";
  const digest = `sha256:${createHash("sha256").update(text).digest("hex")}`;

  const operation: SnapshotOperation = {
    id: "op-classify-test",
    kind: "classify",
    label: "Completed",
    status: "succeeded",
    created_at: dashboard.snapshot_generated_at,
    updated_at: dashboard.snapshot_generated_at,
    operator_retry_allowed: false,
    phases: [],
    public_evidence: [
      {
        event_id: "evt-classification",
        member: "public/job-42-prompt.txt",
        ref: { name: "job-42-prompt.txt", kind: "prompt", iteration: 0, size: text.length, digest },
      },
    ],
  };

  await page.route("**/api/v1/dashboard", (route) =>
    route.fulfill({ json: { ...dashboard, operations: [operation] } }),
  );
  await page.route("**/api/v1/evidence/**", (route) => route.fulfill({ contentType: "text/plain", body: text }));
  await page.goto(`/workflows?operation=${operation.id}`);

  const section = page.getByRole("region", { name: "Classification prompts and logs" });

  await expect(section).toBeVisible();
  await section.getByText("job-42-prompt.txt", { exact: false }).focus();
  await page.keyboard.press("Enter");
  await expect(section.getByText(text, { exact: true })).toBeVisible();
});

test("following a retry across pages keeps the originating row through expansion, history and close", async ({
  page,
}) => {
  const operations = Array.from({ length: 26 }, (_, index) => ({
    ...exhausted,
    id: `op-${String(index).padStart(2, "0")}`,
    label: `Repair ${index}`,
    lineage: index === 0 ? { retry_of: "op-25" } : undefined,
  }));

  await page.route("**/api/v1/dashboard", (route) => route.fulfill({ json: { ...dashboard, operations } }));
  await page.goto("/workflows?view=failed");

  const opener = page.getByRole("button", { name: "Open details for Repair operation op-00", includeHidden: true });

  await opener.click();
  await page.getByRole("tab", { name: "Record" }).click();
  await page.getByRole("link", { name: "Repair · Repair 25" }).click();
  await expect(page.getByRole("heading", { name: "Repair 25" })).toBeVisible();
  await expect(opener).toBeAttached();
  await page.getByRole("link", { name: "Open full screen" }).click();
  await expect(page.getByRole("link", { name: "Collapse to fly-out" })).toBeVisible();
  await page.goBack();
  await expect(page.getByRole("dialog")).toBeVisible();
  await expect(opener).toBeAttached();
  await page.goForward();
  await page.getByRole("button", { name: "Back to operation history" }).click();
  await expect(opener).toBeFocused();
});
