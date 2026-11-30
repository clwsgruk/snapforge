import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";

import type { Dashboard } from "@monitor/lib/dashboard-types";
import DashboardPage from "@monitor/views/dashboard/dashboard-page";

const snapshotDashboard: Dashboard = {
  schema_version: 3,
  snapshot_schema_version: "snapforge-dashboard-v1",
  application_version: "publisher-revision",
  collected_at: "2026-11-30T11:22:31Z",
  snapshot_generated_at: "2026-11-30T12:05:00Z",
  data_sha: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  repository_source: "snapcrafters/tokenator:tokenator.yaml",
  repositories: ["snapcrafters/audacity"],
  failed_runs: [],
  in_progress_runs: [],
  disabled_workflows: [],
  workflow_filename_drift: [],
  pull_requests: [],
  testing_issues: [],
  config_errors: [],
  audit_log: [],
  findings: [
    {
      id: "finding-audacity-build",
      repository: "snapcrafters/audacity",
      kind: "failed-run",
      status: "open",
      summary: "snapcraft pack could not find libportaudio2",
      source_url: "https://github.com/snapcrafters/audacity/actions/runs/555001/attempts/1",
      first_seen_at: "2026-11-30T06:17:00Z",
      last_seen_at: "2026-11-30T11:22:31Z",
    },
  ],
  classification_history: [],
  action_items: [],
  executions: [],
  configuration: {},
  monitor: { running: false },
  summary: { repository_count: 1, failed_count: 1, in_progress_count: 0, needs_review_count: 1, health: "attention" },
  schedule: { cron: "17 * * * *", label: "hourly at :17 UTC, best effort", overdue_after_seconds: 7200 },
  scan_overdue: true,
  coverage: [{ repository: "snapcrafters/obs-studio", collected_at: "2026-11-30T10:21:58Z", stale: true }],
  pending_actions: [
    {
      id: "action-approve-obs",
      kind: "proposal-approval",
      repository: "snapcrafters/obs-studio",
      title: "Approve the desktop entry fix",
      summary: "fix(desktop): point the Icon key at the packaged icon",
      state: "pending",
      created_at: "2026-11-30T09:41:20Z",
    },
  ],
  operations: [
    {
      id: "op-repair-audacity-2",
      kind: "repair",
      status: "failed",
      outcome: "validation-exhausted",
      label: "Validation failed · 3 of 3 attempts",
      reason: "snapcraft-native-lxd rejected all 3 candidates",
      subject: { repository: "snapcrafters/audacity", finding_id: "finding-audacity-build" },
      created_at: "2026-11-30T11:57:40Z",
      updated_at: "2026-11-30T12:03:30Z",
      operator_retry_allowed: true,
      budget: { max_iterations: 3, used_iterations: 3 },
      phases: [
        {
          name: "repair",
          job: "repair",
          status: "success",
          run: { repository: "clwsgruk/snapforge", workflow: "repair.yml", run_id: 17004, run_attempt: 1 },
        },
      ],
      attempts: [
        { iteration: 1, status: "rejected", failed_validator: "snapcraft-native-lxd" },
        { iteration: 2, status: "rejected", failed_validator: "snapcraft-native-lxd" },
        {
          iteration: 3,
          status: "rejected",
          failed_validator: "snapcraft-native-lxd",
          diagnostic: "snapcraft pack failed: base core24 is required",
        },
      ],
    },
  ],
  trusted: true,
  stale: false,
  mutations_enabled: false,
};

afterEach(cleanup);

test("renders the snapshot schedule, times, findings and exhausted repair", () => {
  render(<DashboardPage dashboard={snapshotDashboard} onChanged={() => {}} />);

  expect(screen.getByText("hourly at :17 UTC, best effort")).toBeInTheDocument();
  expect(screen.getByText("Scan overdue")).toBeInTheDocument();
  expect(screen.getAllByText("2026-11-30T11:22:31Z")).toHaveLength(2);
  expect(screen.getByText("2026-11-30T12:05:00Z")).toBeInTheDocument();
  expect(screen.getByText("snapcraft pack could not find libportaudio2")).toBeInTheDocument();
  expect(screen.getByText("Validation failed · 3 of 3 attempts")).toBeInTheDocument();
  expect(screen.getAllByText("Failed validator: snapcraft-native-lxd")).toHaveLength(3);
  expect(screen.getByRole("link", { name: "Open Actions run" })).toHaveAttribute(
    "href",
    "https://github.com/clwsgruk/snapforge/actions/runs/17004/attempts/1",
  );
  expect(screen.queryByText(/next collection|countdown/i)).not.toBeInTheDocument();
});

test("shows weekly branch measurements and non-mutating threshold flags", () => {
  const measured: Dashboard = {
    ...snapshotDashboard,
    latest_measurement: {
      measured_at: "2026-11-30T12:04:00Z",
      measure: {
        tree_bytes: 4 * 1024 * 1024,
        dashboard_bytes: 6 * 1024 * 1024,
        reachable_history_bytes: 260 * 1024 * 1024,
        weekly_growth_bytes: 2 * 1024 * 1024,
        file_count: 1234,
        commit_count: 5678,
        snapshot_fetch_ms: 187,
      },
      snapshot_over_limit: true,
      history_over_limit: true,
    },
  };

  render(<DashboardPage dashboard={measured} onChanged={() => {}} />);

  expect(screen.getByRole("heading", { name: "Data-branch growth" })).toBeInTheDocument();
  expect(screen.getByText("4.00 MiB")).toBeInTheDocument();
  expect(screen.getByText("6.00 MiB")).toBeInTheDocument();
  expect(screen.getByText("260 MiB")).toBeInTheDocument();
  expect(screen.getByText("+2.00 MiB")).toBeInTheDocument();
  expect(screen.getByText("1,234")).toBeInTheDocument();
  expect(screen.getByText("5,678")).toBeInTheDocument();
  expect(screen.getByText("187 ms")).toBeInTheDocument();
  expect(screen.getByText("Over 5 MiB · archive planning flagged")).toBeInTheDocument();
  expect(screen.getByText("Over 250 MiB · rotation review flagged")).toBeInTheDocument();
  expect(screen.getByText("Threshold review flagged")).toBeInTheDocument();
  expect(screen.getByText(/did not compact the snapshot or rotate history/)).toBeInTheDocument();
});

test("shows pending decisions without enabling legacy mutation controls", () => {
  render(<DashboardPage dashboard={snapshotDashboard} onChanged={() => {}} />);

  expect(screen.getByText("Approve the desktop entry fix")).toBeInTheDocument();
  expect(screen.getByText("Read-only snapshot. Decision controls are unavailable.")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Approve and open PR" })).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Start remediation" })).not.toBeInTheDocument();
});

test("distinguishes a stale cache from an untrusted head commit", () => {
  const staleUntrusted: Dashboard = {
    ...snapshotDashboard,
    stale: true,
    fetch_error: "temporary GitHub failure",
    trusted: false,
    trust_warning: "Untrusted data commit: expected snapforge-publisher[bot]. Snapshot is read-only.",
  };

  render(<DashboardPage dashboard={staleUntrusted} onChanged={() => {}} />);

  expect(screen.getByText("Showing a stale cached snapshot")).toBeInTheDocument();
  expect(screen.getByText("temporary GitHub failure")).toBeInTheDocument();
  expect(screen.getByText("Untrusted data-branch snapshot")).toBeInTheDocument();
  expect(screen.getByText(/expected snapforge-publisher\[bot\]/)).toBeInTheDocument();
});
