import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
import { afterEach, expect, test, vi } from "vitest";

import { getDashboard } from "@monitor/app/get-dashboard";
import type { JsonValue } from "@monitor/lib/json";
import { emptyDashboard } from "@monitor/test-dashboard";
import { operations } from "@monitor/test-operations";

afterEach(() => vi.unstubAllGlobals());

const respond = (payload: JsonValue): void => {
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

test.each(["scan_overdue", "stale", "trusted", "mutations_enabled", "writes_enabled"])(
  "requires a boolean %s even on read-only dashboards",
  async (field) => {
    respond({ ...emptyDashboard, [field]: "false" });
    await expect(getDashboard()).rejects.toThrow("Dashboard response was invalid.");
  },
);

test.each([
  { operations: [null] },
  { operations: [{ ...operations[0], phases: [null] }] },
  { operations: [{ ...operations[0], audit_events: [null] }] },
  { pending_actions: [null] },
  { allowed_controls: [{ action: "approve", enabled: "false" }] },
  { allowed_controls: [{ action: "approve", enabled: true, subject_id: 9 }] },
  { csrf_token: {} },
])("rejects malformed dashboard records (case %#)", async (change) => {
  respond({ ...emptyDashboard, ...change });
  await expect(getDashboard()).rejects.toThrow("Dashboard response was invalid.");
});

test("rejects a damaged operation or phase in an otherwise readable projection", () =>
  hegel.testAsync(async (tc) => {
    const operation = tc.draw(gs.sampledFrom(operations.filter((item) => item.phases.length)));
    const phase = tc.draw(gs.sampledFrom(operation.phases));
    const row = { ...operation, phases: [phase] };
    const target = tc.draw(gs.sampledFrom(["id", "label", "updated_at", "job", "status", "run_attempt", "repository"]));
    const invalid = tc.draw(gs.sampledFrom<JsonValue>([null, false, [], {}]));
    const changed = target in phase.run ? { run: { ...phase.run, [target]: invalid } } : { [target]: invalid };
    const damaged = target in phase || target in phase.run ? { phases: [{ ...phase, ...changed }] } : changed;

    respond({ ...emptyDashboard, operations: [row] });
    await expect(getDashboard()).resolves.toMatchObject({ operations: [row] });
    respond({ ...emptyDashboard, operations: [{ ...row, ...damaged }] });
    await expect(getDashboard()).rejects.toThrow("Dashboard response was invalid.");
  }));

test("artifact redaction and receipt links must retain their wire types", () =>
  hegel.testAsync(async (tc) => {
    const run_id = tc.draw(gs.integers({ minValue: 1, maxValue: Number.MAX_SAFE_INTEGER }));
    const repository = emptyDashboard.controller_repository;
    const recorded_at = emptyDashboard.collected_at;

    const file = {
      name: "log",
      digest: "sha256:abcd",
      run_id,
      run_attempt: 1,
      artifact_id: 1,
      expires_at: recorded_at,
      redacted: true,
    };

    const receipt = {
      effect: "comment",
      repository,
      number: 1,
      recorded_at,
      url: `https://github.com/${repository}/issues/1`,
    };

    const operation = tc.draw(gs.sampledFrom(operations));
    const malformed = tc.draw(gs.sampledFrom<JsonValue>([null, 42, [], {}]));
    const redacted = tc.draw(gs.sampledFrom<JsonValue>(["false", malformed]));
    const invalid = { ...file, redacted };

    respond({ ...emptyDashboard, operations: [{ ...operation, evidence: [file], receipts: [receipt] }] });
    await expect(getDashboard()).resolves.toHaveProperty("operations.0.id", operation.id);

    for (const change of [
      { evidence: [invalid] },
      { attempts: [{ iteration: 1, status: "rejected", evidence: [invalid] }] },
      { receipts: [{ ...receipt, url: malformed }] },
    ]) {
      respond({ ...emptyDashboard, operations: [{ ...operation, ...change }] });
      await expect(getDashboard()).rejects.toThrow("Dashboard response was invalid.");
    }
  }));
