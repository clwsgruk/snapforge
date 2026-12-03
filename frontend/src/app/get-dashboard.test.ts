import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
import { afterEach, expect, test, vi } from "vitest";

import { getDashboard } from "@monitor/app/get-dashboard";
import { emptyDashboard } from "@monitor/test-dashboard";

afterEach(() => vi.unstubAllGlobals());

const respond = (payload: unknown): void => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(Response.json(payload)));
};

test("accepts the current dashboard projection", async () => {
  respond(emptyDashboard);
  await expect(getDashboard()).resolves.toEqual(emptyDashboard);
});

test.each([undefined, "snapforge-dashboard-v1"])(
  "rejects snapshot marker %s even when all legacy fields are present",
  async (version) => {
    respond({
      ...emptyDashboard,
      snapshot_schema_version: version,
      monitor: {},
      action_items: [],
      executions: [],
      audit_log: [],
    });
    await expect(getDashboard()).rejects.toThrow("Dashboard response was invalid.");
  },
);

test("requires the current classification history field", async () => {
  respond({ ...emptyDashboard, classification_history: undefined, classifications: [] });
  await expect(getDashboard()).rejects.toThrow("Dashboard response was invalid.");
});

test("rejects an array in the configuration object", async () => {
  respond({ ...emptyDashboard, configuration: [] });
  await expect(getDashboard()).rejects.toThrow("Dashboard response was invalid.");
});

test("rejects controls that cannot be searched as an array", async () => {
  respond({ ...emptyDashboard, allowed_controls: {} });
  await expect(getDashboard()).rejects.toThrow("Dashboard response was invalid.");
});

test("rejects non-boolean snapshot flags", () =>
  hegel.testAsync(async (tc) => {
    const field = tc.draw(gs.sampledFrom(["scan_overdue", "stale", "trusted", "mutations_enabled", "writes_enabled"]));

    const invalid = tc.draw(
      gs.oneOf<unknown>(gs.integers(), gs.text({ maxSize: 25 }), gs.sampledFrom<unknown>([null, [], {}])),
    );

    respond({ ...emptyDashboard, [field]: invalid });
    await expect(getDashboard()).rejects.toThrow("Dashboard response was invalid.");
  }));
