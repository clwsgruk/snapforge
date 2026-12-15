import { expect, type Locator, type Page, type TestInfo } from "@playwright/test";

export const scrollHistoryList = async (page: Page): Promise<void> => {
  const tabs = page.getByRole("navigation", { name: /^Filter .* by / });
  const top = await tabs.evaluate((el) => el.getBoundingClientRect().top);
  const content = page.locator("#dashboard-content");

  const offset = await content.evaluate((el) => {
    el.scrollTop = (el.scrollHeight - el.clientHeight) / 2;

    return el.scrollTop;
  });

  expect(offset).toBeGreaterThan(0);
  expect(await tabs.evaluate((el) => el.getBoundingClientRect().top)).toBe(top);
  await expect(page.getByRole("button", { name: /^Filters/ })).toBeInViewport();
};

const expectVisibleFocus = async (control: Locator): Promise<void> => {
  await expect(control).toBeFocused();
  await expect(control).toHaveCSS("outline-style", "solid");
  expect(
    await control.evaluate((element) => Number.parseFloat(getComputedStyle(element).outlineWidth)),
  ).toBeGreaterThan(0);
};

// Run the same keyboard journey on all three lists with their own records and filters.
export const reviewHistoryRow = async (page: Page, table: Locator, opener: Locator): Promise<void> => {
  const listURL = page.url();

  await opener.press("Space");

  const dialog = page.getByRole("dialog");

  await expect(dialog).toBeVisible();
  expect(await dialog.evaluate((element) => element.matches(":modal"))).toBe(true);
  await expectVisibleFocus(dialog.getByRole("heading").first());
  await expect(dialog.getByRole("tabpanel")).toBeVisible();
  await page.keyboard.press("Shift+Tab");

  const stops = dialog
    .locator('a[href], button:enabled:not([tabindex="-1"]), summary, input:enabled')
    .filter({ visible: true });

  await expect(stops.last()).toBeFocused();
  await page.keyboard.press("Tab");

  const expand = dialog.getByRole("link", { name: "Open full screen" });

  await expectVisibleFocus(expand);
  await expand.press("Enter");

  const collapse = page.getByRole("link", { name: "Collapse to fly-out" });

  await expect(collapse).toBeVisible();
  await expect(table).toBeHidden();
  await page.goBack();
  await expect(dialog).toBeVisible();
  await page.goForward();
  await collapse.click();

  await expect(dialog).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page).toHaveURL(listURL);
  await expectVisibleFocus(opener);

  await opener.click();

  await expect(dialog).toBeVisible();
  await dialog.evaluate(async (element) => {
    await Promise.all(element.getAnimations().map((animation) => animation.finished));
  });

  const bounds = await dialog.boundingBox();

  if (!bounds || bounds.x <= 1) throw new Error("Expected a visible backdrop");

  await page.mouse.click(bounds.x - 1, 16);

  await expect(page).toHaveURL(listURL);
  await expect(dialog).toHaveCount(0);
  await expect(opener).toBeFocused();
};

export const captureHistoryRow = async (
  page: Page,
  opener: Locator,
  info: TestInfo,
  capture: string,
): Promise<void> => {
  await opener.click();

  const dialog = page.getByRole("dialog");

  await expect(dialog.getByRole("tabpanel")).toBeVisible();
  expect(await dialog.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
  await page.screenshot({ path: info.outputPath(`${capture}-flyout.png`), animations: "disabled" });

  await dialog.getByRole("link", { name: "Open full screen" }).click();
  await expect(page.getByRole("link", { name: "Collapse to fly-out" })).toBeVisible();
  expect(
    await page.locator("#dashboard-content").evaluate((element) => element.scrollWidth <= element.clientWidth),
  ).toBe(true);
  await page.screenshot({ path: info.outputPath(`${capture}-expanded.png`), animations: "disabled" });
};
