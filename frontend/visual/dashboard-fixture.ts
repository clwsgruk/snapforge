import type { ActionEventPage, Dashboard, PendingSnapshotAction } from "@monitor/lib/dashboard-types";
import { emptyDashboard } from "@monitor/test-dashboard";
import { operations, snapshot } from "@monitor/test-operations";

const inactiveWorkflow = {
  id: 123,
  repo: "snapcrafters/signal-desktop",
  name: "Sync version with upstream",
  path: ".github/workflows/sync-version.yml",
  state: "disabled_inactivity",
  html_url: "https://github.com/snapcrafters/signal-desktop/blob/candidate/.github/workflows/sync-version.yml",
};

export const enableAction: PendingSnapshotAction = {
  id: "action-enable-sync",
  kind: "enable-workflow",
  repository: inactiveWorkflow.repo,
  finding_id: "finding-inactive-sync",
  operation_id: "op-scan-20261130T1117Z",
  title: "Re-enable inactive workflow",
  summary: "GitHub disabled Sync version with upstream due to inactivity.",
  state: "pending",
  binding_hash: `sha256:${"c".repeat(64)}`,
  created_at: emptyDashboard.collected_at,
  effect: { workflow_id: inactiveWorkflow.id, workflow_url: inactiveWorkflow.html_url },
};

// The persisted fixture supplies the records. Transport fields come from the HTTP fixture.
export const dashboard: Dashboard = {
  ...emptyDashboard,
  ...snapshot.observations,
  comment_recorded_at: { "https://github.com/snapcrafters/signal-desktop/issues/412": "2026-11-30T11:30:40Z" },
  disabled_workflows: [inactiveWorkflow],
  findings: [
    ...snapshot.findings,
    {
      id: "finding-inactive-sync",
      kind: "workflow-inactivity",
      status: "open",
      repository: inactiveWorkflow.repo,
      source_url: inactiveWorkflow.html_url,
      summary: enableAction.summary,
      first_seen_at: enableAction.created_at,
      last_seen_at: enableAction.created_at,
    },
  ],
  classification_history: snapshot.classification_history,
  coverage: snapshot.coverage,
  operations,
  pending_actions: [...snapshot.pending_actions, enableAction],
  allowed_controls: [
    ...snapshot.allowed_controls,
    { action: "enable-workflow", subject_id: enableAction.id, binding_hash: enableAction.binding_hash, enabled: true },
  ],
  csrf_token: "fixture-token",
  writes_enabled: true,
  summary: { repository_count: 3, failed_count: 2, in_progress_count: 0, needs_review_count: 1, health: "attention" },
};

export const actionEventPage: ActionEventPage = {
  events: [
    {
      id: "evt-repair-obs-1-staged",
      occurred_at: "2026-11-30T09:41:30Z",
      action: "pushed-branch",
      external_label: "View staged candidate",
      external_url: "https://github.com/clwsgruk/obs-studio/commit/7ab2c3d4e5f60718293a4b5c6d7e8f9012345678",
      actor_type: "snapforge",
      actor_identity: "github-actions[bot]",
      execution_id: "op-repair-obs-1",
      repository: "snapcrafters/obs-studio",
    },
  ],
  page: 1,
  page_size: 25,
  has_previous: false,
  has_next: false,
  facets: { repositories: ["snapcrafters/obs-studio"], actions: ["pushed-branch"], actors: ["github-actions[bot]"] },
};
