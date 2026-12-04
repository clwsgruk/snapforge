import type { BranchMeasurement, Dashboard, SnapshotOperation } from "@monitor/lib/dashboard-types";

import { dashboard } from "./dashboard-fixture";

const measurement: BranchMeasurement = {
  measured_at: "2026-11-30T12:04:00Z",
  measure: {
    head_sha: "a".repeat(40),
    tree_bytes: 4 * 1024 ** 2,
    dashboard_bytes: 2 * 1024 ** 2,
    reachable_history_bytes: 260 * 1024 ** 2,
    weekly_growth_bytes: 2 * 1024 ** 2,
    file_count: 1234,
    commit_count: 5678,
    snapshot_fetch_ms: 187,
  },
  snapshot_over_limit: false,
  history_over_limit: true,
};

const [original] = dashboard.classification_history;
const [audacity, obs] = dashboard.findings;
const first = { ...original, source_url: audacity.source_url };

const desktop = {
  ...first,
  id: "class-desktop",
  finding_id: obs.id,
  repository: obs.repository,
  classifier_id: "desktop-entry-validation",
  summary: "The desktop entry refers to an icon missing from the package.",
  created_at: "2026-11-30T10:24:00Z",
  source_url: obs.source_url,
};

export const failedJob: SnapshotOperation = {
  id: "op-classifier-provider",
  kind: "classify",
  status: "failed",
  label: "Provider unavailable",
  reason: "The triage model provider was unavailable.",
  subject: { repository: audacity.repository, finding_id: audacity.id },
  created_at: "2026-11-30T11:04:00Z",
  updated_at: "2026-11-30T11:06:00Z",
  operator_retry_allowed: false,
  phases: [],
  owner: {
    ref: "refs/heads/main",
    run: { repository: "clwsgruk/snapforge", workflow: "monitor.yaml", run_id: 7733, run_attempt: 2 },
  },
};

export const analyticsDashboard: Dashboard = {
  ...dashboard,
  latest_measurement: measurement,
  classification_history: [
    first,
    desktop,
    {
      ...first,
      id: "class-audacity-attempt-2",
      created_at: "2026-11-30T11:20:03Z",
      source_url: "https://github.com/snapcrafters/audacity/actions/runs/555001/attempts/2",
    },
    {
      ...desktop,
      id: "class-desktop-service",
      created_at: "2026-11-29T10:24:00Z",
      classifier_id: "remote-build-request",
      summary: "The remote build service rejected the request.",
      source_url: "https://github.com/snapcrafters/obs-studio/actions/runs/551188/attempts/1",
    },
  ],
};
