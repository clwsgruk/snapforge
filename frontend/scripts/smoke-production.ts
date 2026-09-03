import { Window } from "happy-dom";

declare const Bun: {
  file(path: URL): { text(): Promise<string> };
  sleep(milliseconds: number): Promise<void>;
};

const outputRoot = new URL("../../internal/httpserver/dist/", import.meta.url);
const index = await Bun.file(new URL("index.html", outputRoot)).text();
const scriptSource = index.match(/<script[^>]+src="([^"]+\.js)"/)?.[1];
if (!scriptSource) throw new Error("Production bundle script was not found");

const browser = new Window({ url: "https://snapcrafters-monitor.example/" });
Object.assign(globalThis, {
  window: browser,
  document: browser.document,
  navigator: browser.navigator,
  DOMException: browser.DOMException,
});
browser.document.body.innerHTML = '<div id="root"></div>';
globalThis.fetch = async (): Promise<Response> =>
  new Response(JSON.stringify({ error: "No monitor snapshot is available yet." }), {
    status: 503,
    headers: { "Content-Type": "application/json" },
  });

await import(new URL(`.${scriptSource}`, outputRoot).href);
await Bun.sleep(100);

const rendered = browser.document.body.textContent ?? "";
for (const expected of ["Snapcrafters Monitor", "Monitor data unavailable"]) {
  if (!rendered.includes(expected)) {
    throw new Error(`Production bundle did not render expected text: ${expected}`);
  }
}

console.log("Production bundle rendered successfully");
await browser.happyDOM.close();
