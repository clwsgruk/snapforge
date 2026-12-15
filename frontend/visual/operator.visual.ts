import { expect } from "@playwright/test";

import { isJsonObject, isString, type JsonValue } from "@monitor/lib/json";

import { test } from "./browser";
import { dashboard, enableAction } from "./dashboard-fixture";

const requestID = (body: JsonValue): string => {
  if (!isJsonObject(body) || !isString(body.request_id)) throw new Error("Missing submitted request ID");

  return body.request_id;
};

test.beforeEach(async ({ page }) => {
  await page.clock.install({ time: new Date(dashboard.collected_at) });
  await page.route("**/api/v1/dashboard", (route) => route.fulfill({ json: dashboard }));
});

test("the header dispatches a monitor and links to its published scan", async ({ page }) => {
  const scan = dashboard.operations.find((operation) => operation.kind === "scan");

  if (!scan) throw new Error("Missing scan fixture");

  let submitted = "";

  await page.route("**/api/v1/actions", (route) => {
    const body: JsonValue = route.request().postDataJSON();

    submitted = requestID(body);
    expect(route.request().method()).toBe("POST");
    expect(route.request().headers()["x-csrf-token"]).toBe(dashboard.csrf_token);
    expect(body).toEqual({ action: "scan-now", request_id: submitted });

    return route.fulfill({
      status: 202,
      json: { action: "scan-now", request_id: submitted, state: "submitted", submitted_at: dashboard.collected_at },
    });
  });
  await page.goto("/");

  const header = page.locator(".app-header");
  const run = header.getByRole("button", { name: "Run monitor" });
  const notice = header.getByRole("status").filter({ hasText: "Monitor requested" });
  const height = await header.evaluate((el) => el.clientHeight);

  await run.focus();
  await page.keyboard.press("Enter");
  await expect(notice).toBeVisible();
  await expect(notice).toContainText(submitted);
  expect(await header.evaluate((el) => el.clientHeight)).toBe(height);
  await notice.hover();
  await page.clock.fastForward(9_000);
  await expect(notice).toBeVisible();
  await page.mouse.move(0, 0);
  await page.clock.fastForward(8_001);
  await expect(notice).toBeHidden();
  await expect(run).toBeDisabled();
  await page.route("**/api/v1/dashboard", (route) =>
    route.fulfill({ json: { ...dashboard, operations: [{ ...scan, request_id: submitted }] } }),
  );
  await page.clock.fastForward(60_001);
  await expect(notice).toBeHidden();
  await header.getByRole("link", { name: "View scan" }).click();
  await expect(page.getByRole("dialog")).toContainText(scan.id);
  await expect(run).toBeEnabled();
});

test("approves the selected proposal and displays its submitted request", async ({ page }) => {
  const subject = dashboard.pending_actions.find((item) => item.id === "action-approve-obs");

  if (!subject) throw new Error("Missing proposal in the snapshot fixture");

  await page.route("**/api/v1/actions", (route) => {
    const request_id = requestID(route.request().postDataJSON());

    return route.fulfill({
      status: 202,
      json: {
        request_id,
        action: "approve",
        subject_id: subject.id,
        state: "submitted",
        submitted_at: "2026-11-30T12:06:00Z",
      },
    });
  });
  await page.goto("/");

  const request = page.waitForRequest(
    (item) => item.method() === "POST" && new URL(item.url()).pathname === "/api/v1/actions",
  );

  const proposal = page.getByRole("button", { name: new RegExp(subject.title) });
  const otherDecision = page.getByRole("button", { name: /Review an unclassified failure/ });

  await expect(proposal).toHaveAttribute("aria-expanded", "false");

  const background = await proposal.evaluate((el) => getComputedStyle(el).backgroundColor);

  await proposal.hover();
  await expect(proposal).not.toHaveCSS("background-color", background);
  await otherDecision.click();
  await proposal.focus();
  await page.keyboard.press("Enter");
  await expect(otherDecision).toHaveAttribute("aria-expanded", "false");
  await expect(proposal).toHaveAttribute("aria-expanded", "true");
  await page.getByRole("button", { name: "Approve and open PR" }).click();

  const submitted: JsonValue = (await request).postDataJSON();

  expect(submitted).toMatchObject({
    action: "approve",
    subject_id: subject.id,
    expected_binding: subject.binding_hash,
    request_id: expect.stringMatching(/^req-/),
  });

  const id = requestID(submitted);

  await expect(page.getByRole("status").filter({ hasText: id })).toContainText(`Submitted · approve · ${id}`);

  const url = `https://github.com/${subject.repository}/pull/22`;

  await page.route("**/api/v1/dashboard", (route) =>
    route.fulfill({
      json: {
        ...dashboard,
        pending_actions: [{ ...subject, state: "acknowledged", request_id: id }],
        operations: dashboard.operations.map((item) =>
          item.id === subject.operation_id ? { ...item, pull_request_url: url } : item,
        ),
        pull_requests: [{ repo: subject.repository, number: 22, title: subject.summary, url }],
      },
    }),
  );
  await page.clock.fastForward(60_001);
  await expect(proposal).toHaveCount(0);
  await expect(page.getByRole("status").filter({ hasText: id })).toContainText("Decision acknowledged");
  await page.reload();
  await expect(proposal).toHaveCount(0);
  await expect(page.getByText("Validated · 1 of 3 attempts")).toHaveCount(0);

  const pulls = page.getByRole("region", { name: "Open pull requests" });

  await expect(pulls.getByRole("link", { name: /Open pull request 22/ })).toHaveAttribute("href", url);
  await expect(pulls).toContainText(subject.summary);

  const evidence = pulls.getByRole("link", { name: "View repair evidence" });

  await evidence.focus();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("dialog", { name: "Repair operation" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(evidence).toBeFocused();
});

test("opens a decision in a fly-out, expands it, and returns to the same draft", async ({ page }) => {
  await page.goto("/");
  await page.getByRole("button", { name: /Approve the desktop entry fix/ }).click();

  const guidance = page.getByRole("textbox", { name: "Revision guidance" });

  await guidance.fill("Keep the upstream icon name.");

  const opener = page.getByRole("link", { name: "Review repair proposal" });

  await opener.focus();
  await page.keyboard.press("Enter");

  const detail = page.getByRole("dialog", { name: "Repair operation" });

  await expect(detail.getByRole("heading", { name: "Repair operation" })).toBeFocused();
  await detail.getByRole("link", { name: "Open full screen" }).click();

  const full = page.getByRole("region", { name: "Repair operation" });

  await expect(page.getByRole("heading", { name: "Pending decisions" })).toBeHidden();
  await full.getByRole("link", { name: "Collapse to fly-out" }).click();
  await expect(detail).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(opener).toBeFocused();
  await expect(guidance).toHaveValue("Keep the upstream icon name.");

  await page.goBack();
  await expect(page).toHaveURL("/");
  await expect(detail).toHaveCount(0);
  await page.getByRole("heading", { name: "Pending decisions" }).click();
  await expect(page.getByRole("button", { name: /Approve the desktop entry fix/ })).toBeHidden();
  await page.goForward();
  await expect(page).toHaveURL("/?action=action-approve-obs");
  await expect(guidance).toHaveValue("Keep the upstream icon name.");
  await expect(detail).toHaveCount(0);
});

test("requests re-enablement from the decision card and shows its status in the disabled workflows table", async ({
  page,
}) => {
  let posts = 0;
  let submitted = "";

  await page.route("**/api/v1/actions", (route) => {
    const body: JsonValue = route.request().postDataJSON();

    expect(body).toMatchObject({
      action: "enable-workflow",
      subject_id: enableAction.id,
      expected_binding: enableAction.binding_hash,
    });
    posts++;
    submitted = requestID(body);

    return route.fulfill({
      status: 202,
      json: {
        request_id: submitted,
        action: "enable-workflow",
        subject_id: enableAction.id,
        state: "submitted",
        submitted_at: dashboard.collected_at,
      },
    });
  });
  await page.goto("/");

  const table = page.getByRole("table", { name: "Disabled workflows" });

  await expect(table.getByRole("columnheader", { name: "Re-enabled?" })).toBeVisible();
  await page.getByRole("button", { name: /Re-enable inactive workflow/ }).click();

  const card = page.getByRole("region", { name: "Pending decisions" });

  await expect(card.getByRole("link", { name: "View workflow on GitHub" })).toHaveAttribute(
    "href",
    enableAction.effect?.workflow_url ?? "",
  );
  await expect(card.getByRole("link", { name: "View scan details" })).toBeVisible();
  await expect(table.getByRole("button")).toHaveCount(0);
  await card.getByRole("button", { name: "Re-enable workflow" }).click();
  await expect(table.getByText("Pending confirmation")).toBeVisible();
  await expect(card.getByRole("button", { name: "Re-enable workflow" })).toBeDisabled();
  expect(posts).toBe(1);

  const confirmedAt = new Date(Date.parse(enableAction.created_at) + 60_000).toISOString();

  await page.route("**/api/v1/dashboard", (route) =>
    route.fulfill({
      json: {
        ...dashboard,
        pending_actions: [{ ...enableAction, state: "acknowledged", request_id: submitted }],
        allowed_controls: [],
        operations: [
          {
            id: "op-apply-enable-sync",
            kind: "apply",
            status: "succeeded",
            outcome: "completed",
            label: "Completed",
            request_id: submitted,
            subject: {
              repository: enableAction.repository,
              finding_id: enableAction.finding_id,
              action_id: enableAction.id,
            },
            intent: {
              action: enableAction.kind,
              subject_id: enableAction.id,
              expected_binding: enableAction.binding_hash,
            },
            phases: [],
            operator_retry_allowed: false,
            created_at: enableAction.created_at,
            updated_at: confirmedAt,
            receipts: [
              {
                effect: "enable-workflow",
                repository: enableAction.repository,
                workflow_id: enableAction.effect?.workflow_id,
                url: enableAction.effect?.workflow_url,
                recorded_at: confirmedAt,
              },
            ],
          },
        ],
      },
    }),
  );
  await page.clock.fastForward(60_001);
  await expect(page.getByRole("status").filter({ hasText: submitted })).toContainText("Completed");

  const expectPublished = async (): Promise<void> => {
    await page.getByText("Empty sections", { exact: true }).click();

    for (const heading of ["Pending decisions", "Disabled workflows"]) {
      await expect(page.getByRole("listitem").filter({ hasText: heading })).toBeVisible();
    }

    await expect(page.getByRole("link", { name: "View action result" })).toHaveAttribute(
      "href",
      `/?action=${enableAction.id}&operation=op-apply-enable-sync`,
    );
    await expect(card).toHaveCount(0);
    await expect(table).toHaveCount(0);
  };

  await expectPublished();
  await page.reload();
  await expectPublished();
});
