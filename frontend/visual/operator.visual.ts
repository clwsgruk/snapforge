import { expect } from "@playwright/test";

import { isJsonObject, isString, type JsonValue } from "@monitor/lib/json";

import { test } from "./browser";
import { dashboard, enableAction } from "./dashboard-fixture";

const requestID = (body: JsonValue): string => {
  if (!isJsonObject(body) || !isString(body.request_id)) throw new Error("Missing submitted request ID");

  return body.request_id;
};

test.beforeEach(async ({ page }) => {
  await page.clock.setFixedTime(new Date("2026-11-30T12:05:00Z"));
  await page.route("**/api/v1/dashboard", (route) => route.fulfill({ json: dashboard }));
});

test("the header dispatches a monitor and links to its published scan", async ({ page }) => {
  await page.clock.install({ time: new Date(dashboard.collected_at) });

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
  const notice = header.getByRole("status").getByText("Monitor requested");
  const height = await header.evaluate((el) => el.clientHeight);

  await run.focus();
  await page.keyboard.press("Enter");
  await expect(notice).toBeVisible();
  await expect(header.getByRole("status")).toContainText(submitted);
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

test("the sidebar shows plain links when there are decisions and failed operations", async ({ page }) => {
  await page.goto("/");

  const navigation = page.locator(".monitor-navigation");

  await expect(navigation.getByRole("link", { name: "Dashboard", exact: true })).toHaveText("Dashboard");
  await expect(navigation.getByRole("link", { name: "Operations", exact: true })).toHaveText("Operations");
});

test("all five overview tables align their columns and status indicators", async ({ page }) => {
  await page.route("**/api/v1/dashboard", (route) =>
    route.fulfill({
      json: {
        ...dashboard,
        allowed_controls: dashboard.allowed_controls.filter((control) => control.action !== "retry"),
        requested_reruns: [
          {
            id: 43,
            repo: "org/example",
            name: "Build",
            role: "build",
            run_attempt: 1,
            rerun_requested_at: dashboard.snapshot_generated_at,
          },
        ],
        pull_requests: [
          {
            number: 12,
            repo: "org/example",
            title: "Update snap",
            url: "https://github.com/org/example/pull/12",
            isDraft: true,
          },
        ],
      },
    }),
  );
  await page.goto("/");

  const tables = page.getByRole("table");
  const labels = ["Failure", "Disabled due to inactivity", "Open", "Rerun requested", "Draft"];

  await expect(page.getByRole("main").getByRole("heading", { level: 2 })).toHaveText([
    "Pending decisions",
    "Repair status",
    "Failed GitHub workflows",
    "Disabled workflows",
    "Testing issues",
    "GitHub workflow activity",
    "Open pull requests",
  ]);
  await expect(page.getByText("Empty sections", { exact: true })).toHaveCount(0);
  await expect(tables).toHaveCount(labels.length);
  await expect(page.getByRole("table", { name: "Open testing issues" })).toContainText("Comment recorded 34m ago");

  for (const [index, label] of labels.entries()) {
    const table = tables.nth(index);
    const status = table.getByRole("row").nth(1).getByRole("cell").last();

    await expect(table.getByRole("columnheader").last()).toHaveText("Status");
    await expect(status.locator(".status-indicator")).toHaveText(label);
  }

  for (const width of [1440, 864, 768, 390]) {
    await page.setViewportSize({ width, height: 1000 });

    const positions = await tables.evaluateAll((nodes) =>
      nodes.map((table) => ({
        columns: Array.from(table.querySelectorAll("tbody tr:first-child td"), (cell) => {
          const bounds = cell.getBoundingClientRect();

          return [bounds.left, bounds.right];
        }),
        statusStart: table.querySelector(".status-indicator")?.getBoundingClientRect().left,
      })),
    );

    expect(positions[0].columns).toHaveLength(4);

    for (const position of positions.slice(1)) expect(position).toEqual(positions[0]);
  }
});

test("the dashboard and repository failure table fit a narrow viewport", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/");
  await expect(page.getByRole("link", { name: "Open failed workflow for audacity" })).toBeVisible();
  await expect(page.locator("main footer")).toHaveCount(0);
  await page.evaluate(() => document.fonts.ready);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
  expect(await page.evaluate(() => document.documentElement.scrollHeight)).toBe(844);

  const table = page.getByRole("region", { name: "Failed GitHub workflows" }).getByRole("table");

  expect(
    await table.evaluate((node) => {
      const bounds = node.getBoundingClientRect();

      return bounds.left >= 0 && bounds.right <= window.innerWidth && node.scrollWidth <= node.clientWidth;
    }),
  ).toBe(true);
});

test("the brand tag stays flush with the top and aligned with the icons in both sidebar states", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto("/");

  const rail = page.locator(".monitor-navigation");
  const tag = rail.locator(".snapforge-tag");
  const icon = rail.getByRole("link", { name: /Dashboard/ }).locator("svg");

  for (const label of ["Collapse navigation", "Expand navigation"]) {
    const toggle = page.getByRole("button", { name: label });

    await expect(toggle).toBeVisible();
    await expect
      .poll(async () => {
        const [navBox, tagBox, iconBox] = await Promise.all([
          rail.boundingBox(),
          tag.boundingBox(),
          icon.boundingBox(),
        ]);

        if (!navBox || !tagBox || !iconBox) return null;

        return {
          topInset: tagBox.y - navBox.y,
          centerOffset: tagBox.x + tagBox.width / 2 - (iconBox.x + iconBox.width / 2),
        };
      })
      .toEqual({ topInset: 0, centerOffset: 0 });
    await toggle.click();
  }
});

test("the narrow navigation rail keeps its links accessible when collapsed", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/");

  const navigation = page.getByRole("navigation", { name: "Main navigation" });
  const analytics = navigation.getByRole("link", { name: "Analytics" });
  const expand = page.getByRole("button", { name: "Expand navigation" });
  const version = page.getByTitle(dashboard.application_version, { exact: true });

  await expect(expand).toHaveAttribute("aria-expanded", "false");
  await expect(version).toBeHidden();
  await analytics.focus();
  await page.keyboard.press("Enter");
  await expect(analytics).toHaveAttribute("aria-current", "page");
  await expect(page).toHaveURL(/\/analytics$/);
  await expand.click();

  const collapse = page.getByRole("button", { name: "Collapse navigation" });

  await expect(collapse).toHaveAttribute("aria-expanded", "true");
  await expect(version).toBeVisible();
  await expect(version).toHaveText(`Version: ${dashboard.application_version.slice(0, 8)}`);
  await expect.poll(() => version.evaluate((el) => el.clientWidth >= el.scrollWidth)).toBe(true);

  const labelBox = await version.boundingBox();
  const toggleBox = await collapse.boundingBox();

  expect(labelBox && toggleBox && labelBox.x + labelBox.width <= toggleBox.x).toBe(true);
  expect(
    labelBox && toggleBox && Math.abs(labelBox.y + labelBox.height / 2 - (toggleBox.y + toggleBox.height / 2)),
  ).toBeLessThan(1);
  await collapse.press("Enter");
  await expect(version).toBeHidden();
  await expect(navigation.locator("[parenturl], [depth]")).toHaveCount(0);
});

test("keyboard opens an operation and returns focus to its trigger", async ({ page }) => {
  await page.goto("/workflows");

  const opener = page.getByRole("button", { name: "Open details for Repair operation op-repair-audacity-2" });

  await opener.focus();
  await page.keyboard.press("Enter");

  const detail = page.getByRole("dialog", { name: "Repair operation" });

  await expect(detail.getByRole("heading", { name: "Repair operation" })).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(detail).toHaveCount(0);
  await expect(opener).toBeFocused();
});

test("a pending repair links to its owning workflow before any phases are published", async ({ page }) => {
  const pending = {
    id: "op-queued-repair",
    kind: "repair",
    label: "Pending",
    status: "pending",
    created_at: dashboard.collected_at,
    updated_at: dashboard.collected_at,
    operator_retry_allowed: false,
    subject: { repository: "snapcrafters/webkitgtk-sdk" },
    phases: [],
    owner: {
      ref: "refs/heads/main",
      run: { repository: "clwsgruk/snapforge", workflow: "monitor.yaml", run_id: 17009, run_attempt: 2 },
    },
  };

  await page.route("**/api/v1/dashboard", (route) => route.fulfill({ json: { ...dashboard, operations: [pending] } }));
  await page.goto("/");

  const card = page.getByRole("region", { name: "Repair status" });
  const run = "https://github.com/clwsgruk/snapforge/actions/runs/17009/attempts/2";

  await expect(card.getByRole("link", { name: /Open repair workflow run/ })).toHaveAttribute("href", run);

  const opener = card.getByRole("link", { name: "View repair details" });

  await opener.focus();
  await page.keyboard.press("Enter");

  const flyout = page.getByRole("dialog", { name: "Repair operation" });

  await expect(flyout.getByRole("link", { name: /Run #17009 · attempt 2/ })).toHaveAttribute("href", run);
  await page.keyboard.press("Escape");
  await expect(opener).toBeFocused();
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
  await page.goForward();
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
  await page.reload();
  await page.getByText("Empty sections", { exact: true }).click();
  await expect(page.getByRole("listitem").filter({ hasText: "Disabled workflows" })).toBeVisible();
  await expect(table).toHaveCount(0);
});

test("a report link keeps the verified historical revision through navigation", async ({ page }) => {
  const revision = "b".repeat(40);
  const path = "/workflows/operations/op-repair-audacity-2";

  await page.route(`**/api/v1/dashboard?revision=${revision}`, (route) =>
    route.fulfill({ json: { ...dashboard, data_sha: revision, mutations_enabled: false, csrf_token: undefined } }),
  );
  await page.goto(`${path}?revision=${revision}`);

  const detail = page.getByRole("region", { name: "Repair operation" });

  await expect(detail).toBeVisible();
  await expect(page.getByText(revision.slice(0, 12))).toBeVisible();
  await expect(page.getByRole("button", { name: "Run monitor" })).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Open current dashboard" })).toHaveAttribute("href", path);
  await detail.getByRole("link", { name: "Collapse to fly-out" }).click();
  await expect(page.getByRole("dialog", { name: "Repair operation" })).toBeVisible();
  await expect(page).toHaveURL(new RegExp("revision=" + revision));
  await page.keyboard.press("Escape");
  await page.getByRole("navigation").getByRole("link", { name: "Analytics" }).click();
  await expect(page).toHaveURL(`/analytics?revision=${revision}`);
});
