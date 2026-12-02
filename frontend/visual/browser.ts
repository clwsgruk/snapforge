import { expect, test as base } from "@playwright/test";

// Keep browser exceptions and failed asset loads visible in every dashboard review.
export const test = base.extend({
  page: async ({ page }, use) => {
    const failures: string[] = [];

    page.on("pageerror", (error) => failures.push(error.message));
    page.on("console", (message) => {
      if (message.type() === "error") failures.push(message.text());
    });
    page.on("response", (response) => {
      if (response.status() >= 400 && /\/(icons|assets)\//.test(response.url())) failures.push(response.url());
    });
    await use(page);
    expect(failures).toEqual([]);
  },
});
