import { afterEach, describe, expect, it, vi } from "vitest";

import { githubLink, readAnalytics } from "./analytics-api";

const overview = {
  as_of: 42,
  matches: 0,
  jobs: 0,
  repositories: 0,
  incomplete: 0,
  days: [],
  classifiers: [],
  repository_facets: [],
  classifier_facets: [],
  policies: [],
  coverage: [],
};

afterEach(() => vi.unstubAllGlobals());

describe("classifier analytics requests", () => {
  it("pins matches to the summary snapshot while retaining filters", async () => {
    const fetch = vi
      .fn<typeof globalThis.fetch>()
      .mockResolvedValueOnce(Response.json(overview))
      .mockResolvedValueOnce(Response.json({ as_of: 42, items: [], next_cursor: 0 }));

    vi.stubGlobal("fetch", fetch);
    await readAnalytics(
      "classifier=external-transport&repository=snapcrafters%2Fexample",
      new AbortController().signal,
    );
    expect(fetch.mock.calls[1]?.[0]).toBe(
      "/api/v1/analytics/matches?classifier=external-transport&repository=snapcrafters%2Fexample&as_of=42",
    );
  });

  it("rejects malformed successful responses before rendering", async () => {
    vi.stubGlobal("fetch", vi.fn<typeof globalThis.fetch>().mockResolvedValue(Response.json({ matches: "many" })));
    await expect(readAnalytics("", new AbortController().signal)).rejects.toThrow("Analytics response was invalid");
  });

  it("shows the API validation message", async () => {
    vi.stubGlobal(
      "fetch",
      vi
        .fn<typeof globalThis.fetch>()
        .mockResolvedValue(Response.json({ error: "Invalid date range" }, { status: 400 })),
    );
    await expect(readAnalytics("from=tomorrow", new AbortController().signal)).rejects.toThrow("Invalid date range");
  });

  it("allows verified GitHub links and rejects unsafe or credential-bearing URLs", () => {
    expect(githubLink("https://github.com/snapcrafters/example/actions/runs/1/attempts/2")).toContain("/attempts/2");

    for (const value of [
      "javascript:alert(1)",
      "https://github.com.evil.invalid/run",
      "https://user:secret@github.com/run",
      "relative/path",
    ]) {
      expect(githubLink(value)).toBeUndefined();
    }
  });
});
