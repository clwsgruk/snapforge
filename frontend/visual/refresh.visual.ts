import { expect, test } from "@playwright/test";

import { dashboard } from "./dashboard-fixture";

test("a failed refresh preserves guidance and withholds all actions until recovery", async ({ page }) => {
  await page.clock.install();

  let offline = false;
  const writes: string[] = [];

  await page.route("**/api/v1/dashboard", (route) =>
    route.fulfill(offline ? { status: 503, json: { error: "Offline" } } : { json: dashboard }),
  );
  await page.route("**/api/v1/actions", (route) => {
    writes.push(route.request().method());

    return route.abort();
  });
  await page.goto("/");
  await page.getByRole("button", { name: /Approve the desktop entry fix/ }).click();

  const run = page.getByRole("button", { name: "Run monitor" });
  const approve = page.getByRole("button", { name: "Approve and open PR" });
  const draft = page.getByRole("textbox", { name: "Revision guidance" });

  await draft.fill("Preserve the icon.");
  await expect(run).toBeEnabled();
  await expect(approve).toBeEnabled();
  offline = true;
  await page.clock.fastForward(60001);
  await expect(page.getByRole("alert")).toContainText("Offline");
  await expect(run).toBeDisabled();
  await expect(approve).toBeDisabled();
  await expect(draft).toHaveValue("Preserve the icon.");

  offline = false;
  await page.clock.fastForward(60001);
  await expect(run).toBeEnabled();
  await expect(approve).toBeEnabled();
  await expect(draft).toHaveValue("Preserve the icon.");
  expect(writes).toEqual([]);
});
