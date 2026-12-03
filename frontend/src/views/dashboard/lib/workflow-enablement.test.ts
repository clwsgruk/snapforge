import { expect, test } from "vitest";

import type { Finding, PendingSnapshotAction, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { emptyDashboard } from "@monitor/test-dashboard";
import { disabledWorkflowStatus, workflowEnableAction } from "@monitor/views/dashboard/lib/workflow-enablement";

const repository = "snapcrafters/example";
const url = `https://github.com/${repository}/blob/main/.github/workflows/check.yml`;

const action: PendingSnapshotAction = {
  id: "action-enable",
  kind: "enable-workflow",
  repository,
  finding_id: "finding-one",
  request_id: "req-one",
  title: "",
  summary: "",
  binding_hash: "binding-one",
  state: "acknowledged",
  created_at: "",
  effect: { workflow_id: 42, workflow_url: url },
};

const finding: Finding = {
  id: "finding-one",
  repository,
  kind: "workflow-inactivity",
  status: "open",
  source_url: url,
  summary: "",
  first_seen_at: "",
  last_seen_at: "2026-12-03T17:00:00Z",
};

const receipt = { effect: "enable-workflow", repository, workflow_id: 42, url, recorded_at: "2026-12-03T17:04:00Z" };

const apply: SnapshotOperation = {
  id: "op-apply-one",
  kind: "apply",
  status: "succeeded",
  outcome: "completed",
  label: "Completed",
  request_id: action.request_id,
  subject: { repository, finding_id: action.finding_id, action_id: action.id },
  intent: { action: "enable-workflow", subject_id: action.id, expected_binding: action.binding_hash },
  phases: [],
  operator_retry_allowed: false,
  receipts: [receipt],
  created_at: "",
  updated_at: "",
};

test.each(["completed", "already-applied"])("hides the disabled workflow for %s with the exact receipt", (outcome) => {
  expect(
    disabledWorkflowStatus({ ...emptyDashboard, findings: [finding], operations: [{ ...apply, outcome }] }, action),
  ).toBeUndefined();
});

test("a newer disabled observation takes precedence over a past enable", () => {
  const newer = { ...finding, last_seen_at: "2026-12-03T18:00:00Z" };

  expect(disabledWorkflowStatus({ ...emptyDashboard, findings: [newer], operations: [apply] }, action)).toBe(
    "No · observed disabled again",
  );
});

test("an untrusted enable receipt keeps the disabled workflow visible", () => {
  const dashboard = { ...emptyDashboard, trusted: false, findings: [finding], operations: [apply] };

  expect(disabledWorkflowStatus(dashboard, action)).toBe("Unconfirmed");
});

test.each(["", receipt.recorded_at])("keeps the row when the observation and receipt cannot be ordered", (lastSeen) => {
  const dashboard = { ...emptyDashboard, findings: [{ ...finding, last_seen_at: lastSeen }], operations: [apply] };

  expect(disabledWorkflowStatus(dashboard, action)).toBe("Unconfirmed");
});

test.each([
  { request_id: "req-other" },
  { intent: { ...apply.intent!, expected_binding: "other" } },
  { subject: { ...apply.subject, finding_id: "previous-episode" } },
  { receipts: [] },
  { receipts: [{ ...receipt, workflow_id: 43 }] },
  { receipts: [{ ...receipt, repository: "another/repo" }] },
  { receipts: [{ ...receipt, url: url + "-other" }] },
  { receipts: [{ ...receipt, effect: "rerun" }] },
])("withholds confirmation for a mismatched operation or receipt %j", (change) => {
  expect(
    disabledWorkflowStatus({ ...emptyDashboard, findings: [finding], operations: [{ ...apply, ...change }] }, action),
  ).toBe("Unconfirmed");
});

test("distinguishes a published credential skip from the pending manual retry", () => {
  const dashboard = {
    ...emptyDashboard,
    operations: [{ ...apply, status: "skipped", outcome: "skipped-no-write-credential", receipts: [] }],
  };

  expect(disabledWorkflowStatus(dashboard, action)).toBe("No · skipped (no write credential)");
  expect(disabledWorkflowStatus(dashboard, action, "req-later")).toBe("Pending confirmation");
});

test("matches the open inactivity episode for the observed workflow", () => {
  const workflow = {
    id: 42,
    name: "Check",
    repo: repository,
    path: ".github/workflows/check.yml",
    state: "disabled_inactivity",
    html_url: url,
  };

  const previous = { ...finding, id: "previous-episode", status: "resolved" as const };

  const dashboard = {
    ...emptyDashboard,
    findings: [previous, finding],
    pending_actions: [
      { ...action, finding_id: previous.id },
      { ...action, effect: { ...action.effect, workflow_id: 41 } },
      action,
    ],
  };

  expect(workflowEnableAction(dashboard, workflow)).toBe(action);
  expect(workflowEnableAction(dashboard, { ...workflow, state: "disabled_manually" })).toBeUndefined();
  expect(workflowEnableAction({ ...dashboard, findings: [previous] }, workflow)).toBeUndefined();
});
