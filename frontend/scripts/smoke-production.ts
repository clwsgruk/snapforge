import { Window } from "happy-dom";

import { emptyDashboard } from "@monitor/test-dashboard";

declare const Bun: {
  file(path: URL): Blob & { exists(): Promise<boolean> };
  sleep(milliseconds: number): Promise<void>;
};

const outputRoot = new URL("../../internal/dashboard/dist/", import.meta.url);
const index = await Bun.file(new URL("index.html", outputRoot)).text();
const scriptSource = index.match(/<script[^>]+src="([^"]+\.js)"/)?.[1];

if (!scriptSource) throw new Error("Production bundle script was not found");

for (const icon of [
  "edit",
  "close",
  "fullscreen",
  "exit-fullscreen",
  "home",
  "settings",
  "chevron-left",
  "chevron-right",
  "repository",
  "spinner",
  "status",
  "clipboard-list",
  "terminal",
  "statistics",
  "collapse-side-nav",
  "expand-side-nav",
]) {
  if (!(await Bun.file(new URL(`icons/${icon}.svg`, outputRoot)).exists())) {
    throw new Error(`Production icon is missing: ${icon}`);
  }
}

const styleSource = index.match(/<link[^>]+href="([^"]+\.css)"/)?.[1];

if (!styleSource) throw new Error("Production stylesheet was not found");

const stylesheet = await Bun.file(new URL(`.${styleSource}`, outputRoot)).text();
const iconPaths = new Set([...stylesheet.matchAll(/url\(["']?(\/icons\/[\w-]+\.svg)/g)].map((match) => match[1]));

for (const path of iconPaths) {
  if (!(await Bun.file(new URL(`.${path}`, outputRoot)).exists()))
    throw new Error(`Production icon is missing: ${path}`);
}

const fonts = [...stylesheet.matchAll(/url\(["']?([^"')]+\.woff2)["']?\)/g)];

if (fonts.length === 0) throw new Error("Production fonts were not bundled");

for (const [, font] of fonts) {
  const fontURL = font.startsWith("/")
    ? new URL(`.${font}`, outputRoot)
    : new URL(font, new URL(`.${styleSource}`, outputRoot));

  if ((await Bun.file(fontURL).slice(0, 4).text()) !== "wOF2") throw new Error(`Invalid production font: ${font}`);
}

const browser = new Window({ url: "https://snapforge.example/" });

Object.assign(globalThis, {
  window: browser,
  document: browser.document,
  navigator: browser.navigator,
  DOMException: browser.DOMException,
  MutationObserver: browser.MutationObserver,
  ResizeObserver: browser.ResizeObserver,
});
browser.document.body.innerHTML = '<div id="root"></div>';

const waitForText = async (text: string): Promise<void> => {
  const deadline = Date.now() + 5000;

  while (!browser.document.body.textContent.includes(text)) {
    if (Date.now() >= deadline) throw new Error(`Production bundle did not render expected text: ${text}`);

    await Bun.sleep(10);
  }
};

globalThis.fetch = async (): Promise<Response> => Response.json({ error: "GitHub unavailable" }, { status: 503 });
await import(new URL(`.${scriptSource}`, outputRoot).href);
await waitForText("GitHub unavailable");

globalThis.fetch = async (): Promise<Response> => Response.json(emptyDashboard);
browser.history.pushState(null, "", `/?revision=${emptyDashboard.data_sha}`);
browser.dispatchEvent(new browser.PopStateEvent("popstate"));
await waitForText("All dashboard sections are empty.");

for (const text of ["Snapforge", "Agent Runs", "Historical revision", "Read-only"]) await waitForText(text);

if (browser.document.querySelector('[role="alert"]')) throw new Error("Dashboard error persisted after recovery");

console.log("Production bundle rendered successfully");
await browser.happyDOM.close();
