import { afterEach, expect, test, vi } from "vitest";

import { getConfiguration, updateConfiguration } from "@monitor/views/configuration/configuration-actions";

const snapshot = { revision: 2, settings: [] };

afterEach(() => vi.unstubAllGlobals());

test("validates recovery state in configuration responses", async () => {
  const fetchMock = vi
    .fn<typeof fetch>()
    .mockResolvedValueOnce(new Response(JSON.stringify({ ...snapshot, recovery_error: "Reconciliation required" })))
    .mockResolvedValueOnce(new Response(JSON.stringify({ ...snapshot, recovery_error: {} })));

  vi.stubGlobal("fetch", fetchMock);
  await expect(getConfiguration()).resolves.toHaveProperty("recovery_error", "Reconciliation required");
  await expect(getConfiguration()).rejects.toThrow("Configuration response was invalid.");
});

test("loads the revisioned configuration snapshot", async () => {
  const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(new Response(JSON.stringify(snapshot), { status: 200 }));

  vi.stubGlobal("fetch", fetchMock);
  await expect(getConfiguration()).resolves.toEqual(snapshot);
  expect(fetchMock).toHaveBeenCalledWith("/api/v1/configuration", {
    headers: { Accept: "application/json" },
    signal: undefined,
  });
});

test("sends a confirmed override batch with CSRF protection", async () => {
  const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(new Response(JSON.stringify(snapshot), { status: 200 }));

  vi.stubGlobal("fetch", fetchMock);
  await updateConfiguration(1, { "write-actions": true, "notification-user": null }, "token", true);
  expect(fetchMock).toHaveBeenCalledWith("/api/v1/configuration", {
    method: "PATCH",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", "X-CSRF-Token": "token" },
    body: JSON.stringify({
      revision: 1,
      changes: { "write-actions": true, "notification-user": null },
      confirm_write_actions: true,
    }),
  });
});
