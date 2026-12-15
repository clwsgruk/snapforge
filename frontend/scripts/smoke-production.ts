import { Window } from "happy-dom";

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
globalThis.fetch = async (): Promise<Response> =>
  new Response(JSON.stringify({ error: "Initial snapshot fetch failed: GitHub unavailable" }), {
    status: 503,
    headers: { "Content-Type": "application/json" },
  });

await import(new URL(`.${scriptSource}`, outputRoot).href);
await Bun.sleep(100);

const rendered = browser.document.body.textContent;

for (const expected of ["Snapforge", "Agent Runs", "Initial snapshot fetch failed"]) {
  if (!rendered.includes(expected)) {
    throw new Error(`Production bundle did not render expected text: ${expected}`);
  }
}

console.log("Production bundle rendered successfully");
await browser.happyDOM.close();
