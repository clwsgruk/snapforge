import { afterEach, expect, test, vi } from "vitest";

import { getDashboard } from "@monitor/app/get-dashboard";

const response = {
  schema_version: 3,
  application_version: "1234567890abcdef",
  collected_at: "2026-09-04T17:00:04Z",
  repository_source: "snapcrafters/tokenator:tokenator.yaml",
  repositories: [],
  failed_runs: [],
  in_progress_runs: [],
  disabled_workflows: [],
  workflow_filename_drift: [],
  pull_requests: [],
  testing_issues: [],
  config_errors: [],
  audit_log: [],
  findings: [],
  classification_history: [],
  action_items: [],
  executions: [],
  configuration: { "write-actions": true },
  monitor: { running: true },
  summary: {
    repository_count: 0,
    failed_count: 0,
    in_progress_count: 0,
    needs_review_count: 0,
    health: "healthy",
  },
};

afterEach(() => vi.unstubAllGlobals());

test("accepts the current dashboard response fields", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(JSON.stringify(response), { status: 200 })));
  await expect(getDashboard()).resolves.toMatchObject({ configuration: { "write-actions": true } });
});

test("rejects removed legacy action and classification fields", async () => {
  const { action_items: _actionItems, classification_history: _history, ...withoutCurrentFields } = response;

  vi.stubGlobal(
    "fetch",
    vi
      .fn()
      .mockResolvedValue(
        new Response(JSON.stringify({ ...withoutCurrentFields, actions: [], classifications: [] }), { status: 200 }),
      ),
  );
  await expect(getDashboard()).rejects.toThrow("Dashboard response was invalid.");
});
