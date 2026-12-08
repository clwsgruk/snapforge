import { expect, type Locator, type Page, type TestInfo } from "@playwright/test";

// Run the same keyboard journey on all three lists with their own records and filters.
export const reviewHistoryRow = async (page: Page, opener: Locator, info: TestInfo, capture: string): Promise<void> => {
  const listURL = page.url();

  await opener.press("Space");

  const dialog = page.getByRole("dialog");

  await expect(dialog).toBeVisible();
  expect(await dialog.evaluate((element) => element.matches(":modal"))).toBe(true);
  await expect(dialog.getByRole("heading").first()).toBeFocused();
  await page.keyboard.press("Shift+Tab");
  await page.keyboard.press("Tab");

  const expand = dialog.getByRole("link", { name: "Open full screen" });

  await expect(expand).toBeFocused();
  expect(await dialog.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
  await page.screenshot({ path: info.outputPath(`${capture}-flyout.png`), animations: "disabled" });

  await expand.press("Enter");

  const collapse = page.getByRole("link", { name: "Collapse to fly-out" });

  await expect(collapse).toBeVisible();
  await expect(page.getByRole("table")).toHaveCount(0);
  await page.screenshot({ path: info.outputPath(`${capture}-expanded.png`), animations: "disabled" });
  await page.goBack();
  await expect(dialog).toBeVisible();
  await page.goForward();
  await collapse.click();

  await expect(dialog).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page).toHaveURL(listURL);
  await expect(opener).toBeFocused();

  await opener.click();

  await expect(dialog).toBeVisible();
  await dialog.evaluate(async (element) => {
    await Promise.all(element.getAnimations().map((animation) => animation.finished));
  });

  const bounds = await dialog.boundingBox();

  if (bounds && bounds.x > 1) await page.mouse.click(bounds.x - 1, 16);
  else await dialog.getByRole("button", { name: /^Close / }).click();

  await expect(page).toHaveURL(listURL);
  await expect(dialog).toHaveCount(0);
  await expect(opener).toBeFocused();
};
