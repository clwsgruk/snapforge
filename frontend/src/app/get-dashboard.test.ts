import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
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

type SnapshotInput = {
  repository: string;
  summary: string;
  sha: string;
  runID: number;
  attempts: number;
  trusted: boolean;
  stale: boolean;
  scanOverdue: boolean;
};

const realisticSnapshot = ({
  repository,
  summary,
  sha,
  runID,
  attempts,
  trusted,
  stale,
  scanOverdue,
}: SnapshotInput): Record<string, unknown> => ({
  ...response,
  application_version: "2026.11.30-9680a94",
  collected_at: "2026-11-30T11:22:31Z",
  snapshot_schema_version: "snapforge-dashboard-v1",
  snapshot_generated_at: "2026-11-30T12:05:00Z",
  data_sha: sha,
  controller_repository: "clwsgruk/snapforge",
  repositories: [repository],
  failed_runs: [
    {
      repo: repository,
      id: runID,
      name: "Build",
      role: "build",
      status: "completed",
      conclusion: "failure",
      run_attempt: 1,
      html_url: `https://github.com/${repository}/actions/runs/${runID}`,
    },
  ],
  findings: [
    {
      id: `finding-${runID}`,
      repository,
      kind: "failed-run",
      status: "open",
      summary,
      source_url: `https://github.com/${repository}/actions/runs/${runID}/attempts/1`,
      first_seen_at: "2026-11-30T06:17:00Z",
      last_seen_at: "2026-11-30T11:22:31Z",
    },
  ],
  classification_history: [
    {
      id: `classification-${runID}`,
      finding_id: `finding-${runID}`,
      repository,
      revision: 1,
      classifier_id: "snapcraft-missing-stage-package",
      disposition: "non-transient",
      confidence: 0.92,
      summary,
      evidence: ["E: Unable to locate package libportaudio2"],
      authoritative: true,
      created_at: "2026-11-30T06:20:03Z",
    },
  ],
  configuration: {},
  monitor: { running: false },
  summary: { repository_count: 1, failed_count: 1, in_progress_count: 0, needs_review_count: 1, health: "attention" },
  schedule: { cron: "17 * * * *", label: "hourly at :17 UTC, best effort", overdue_after_seconds: 7200 },
  scan_overdue: scanOverdue,
  coverage: [{ repository, collected_at: "2026-11-30T11:22:31Z", scan_id: "scan-20261130T1117Z", stale: false }],
  operations: [
    {
      id: `op-repair-${runID}`,
      kind: "repair",
      status: "failed",
      outcome: "validation-exhausted",
      label: `Validation failed · ${attempts} of 3 attempts`,
      reason: "snapcraft-native-lxd rejected the candidates",
      subject: { repository, finding_id: `finding-${runID}` },
      created_at: "2026-11-30T11:57:40Z",
      updated_at: "2026-11-30T12:03:30Z",
      operator_retry_allowed: true,
      budget: { max_iterations: 3, used_iterations: attempts },
      phases: [
        {
          name: "repair",
          job: "repair",
          status: "success",
          run: { repository: "clwsgruk/snapforge", workflow: "repair.yml", run_id: runID, run_attempt: 1 },
        },
      ],
      attempts: Array.from({ length: attempts }, (_, index) => ({
        iteration: index + 1,
        status: "rejected",
        failed_validator: "snapcraft-native-lxd",
        diagnostic: summary,
      })),
    },
  ],
  pending_actions: [
    {
      id: `action-${runID}`,
      kind: "proposal-approval",
      repository,
      title: "Approve the desktop entry fix",
      summary: "fix(desktop): point the Icon key at the packaged icon",
      state: "pending",
      created_at: "2026-11-30T09:41:20Z",
    },
  ],
  trusted,
  stale,
  mutations_enabled: false,
});

afterEach(() => vi.unstubAllGlobals());

test("accepts the current dashboard response fields", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(JSON.stringify(response), { status: 200 })));
  await expect(getDashboard()).resolves.toMatchObject({ configuration: { "write-actions": true } });
});

test("accepts realistic data-branch snapshots and preserves their health flags", () =>
  hegel.testAsync(async (tc) => {
    const repository = tc.draw(
      gs.sampledFrom(["snapcrafters/audacity", "snapcrafters/obs-studio", "snapcrafters/signal-desktop"]),
    );

    const summary = tc.draw(
      gs.sampledFrom([
        "snapcraft pack could not find libportaudio2",
        "Desktop entry validation failed: Icon key points to a missing file",
        "snapcraft pack failed: build-snaps core24 requires base core24",
      ]),
    );

    const sha = tc.draw(gs.sampledFrom(["a".repeat(40), "b".repeat(40), "0123456789abcdef0123456789abcdef01234567"]));
    const runID = tc.draw(gs.integers({ minValue: 100000, maxValue: 999999 }));
    const attempts = tc.draw(gs.integers({ minValue: 1, maxValue: 3 }));
    const trusted = tc.draw(gs.booleans());
    const stale = tc.draw(gs.booleans());
    const scanOverdue = tc.draw(gs.booleans());
    const snapshot = realisticSnapshot({ repository, summary, sha, runID, attempts, trusted, stale, scanOverdue });

    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(JSON.stringify(snapshot), { status: 200 })));

    const dashboard = await getDashboard();

    expect(dashboard.repositories).toEqual([repository]);
    expect(dashboard.findings?.[0]).toMatchObject({ repository, summary });
    expect(dashboard.operations?.[0].attempts).toHaveLength(attempts);
    expect(dashboard).toMatchObject({ trusted, stale, scan_overdue: scanOverdue, data_sha: sha });
  }));

test("rejects non-boolean health fields within realistic snapshots", () =>
  hegel.testAsync(async (tc) => {
    const field = tc.draw(gs.sampledFrom(["stale", "trusted", "scan_overdue", "mutations_enabled"] as const));
    const invalidValue = tc.draw(gs.sampledFrom<unknown>([null, 0, 1, "false", [], {}]));

    const snapshot: Record<string, unknown> = realisticSnapshot({
      repository: "snapcrafters/audacity",
      summary: "snapcraft pack could not find libportaudio2",
      sha: "a".repeat(40),
      runID: 555001,
      attempts: 3,
      trusted: true,
      stale: false,
      scanOverdue: true,
    });

    snapshot[field] = invalidValue;

    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(JSON.stringify(snapshot), { status: 200 })));
    await expect(getDashboard()).rejects.toThrow("Dashboard response was invalid.");
  }));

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
