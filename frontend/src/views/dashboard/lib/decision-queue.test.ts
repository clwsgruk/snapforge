import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
import { expect, test } from "vitest";

import type { Dashboard, PendingSnapshotAction, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { emptyDashboard } from "@monitor/test-dashboard";
import { decisionQueue, type DecisionQueue } from "@monitor/views/dashboard/lib/decision-queue";

const repository = "org/example";
const request_id = "req-action";

const action: PendingSnapshotAction = {
  id: "decision",
  kind: "rerun",
  repository,
  finding_id: "finding",
  title: "Rerun build",
  binding_hash: "hash",
  summary: "",
  state: "pending",
  created_at: emptyDashboard.collected_at,
};

const repair: SnapshotOperation = {
  id: "original",
  kind: "repair",
  subject: { repository, finding_id: action.finding_id },
  label: "Failed",
  status: "failed",
  created_at: action.created_at,
  updated_at: action.created_at,
  phases: [],
  operator_retry_allowed: true,
};

const queueFor = (operations: SnapshotOperation[]): DecisionQueue => decisionQueue({ ...emptyDashboard, operations });

test("dismissal retires its own repair without hiding a separate repair for the same finding", () => {
  const other = { ...repair, id: "other" };

  const dismiss: SnapshotOperation = {
    ...repair,
    kind: "decision",
    id: "dismiss",
    status: "succeeded",
    outcome: "dismissed",
    intent: { action: "dismiss", subject_id: repair.id },
  };

  expect(queueFor([repair, other]).statusRepairs.map((item) => item.id)).toEqual(["original", "other"]);
  expect(queueFor([repair, dismiss, other]).statusRepairs.map((item) => item.id)).toEqual(["other"]);
});

test("a resumable retry appears once and gives way to the running repair", () => {
  const retry = { ...repair, id: "retry", request_id, status: "pending", lineage: { retry_of: repair.id } };

  const decision: SnapshotOperation = {
    ...repair,
    kind: "decision",
    id: "decision",
    request_id,
    status: "succeeded",
    outcome: "retry-requested",
    intent: { action: "retry", subject_id: repair.id },
  };

  const pending = queueFor([retry, decision, repair]);

  expect(pending.retryOperations).toMatchObject([{ operation: repair, child: retry }]);
  expect(pending.statusRepairs).toEqual([]);

  const running = queueFor([repair, { ...retry, status: "running" }, decision]);

  expect(running.retryOperations).toEqual([]);
  expect(running.statusRepairs.map((item) => item.id)).toEqual(["retry"]);
});

test.each(["pending", "submitted", "invalidated"] as const)("automatic %s notices stay out of the queue", (state) => {
  const notice = { ...action, kind: "notify", state, request_id: state === "pending" ? undefined : request_id };

  const apply: SnapshotOperation = {
    ...repair,
    id: "op-auto-apply-previous",
    kind: "apply",
    request_id,
    status: "pending",
    intent: { action: "notify", subject_id: action.id, expected_binding: action.binding_hash },
  };

  const dashboard = { ...emptyDashboard, pending_actions: [notice], operations: notice.request_id ? [apply] : [] };

  expect(decisionQueue(dashboard).actions).toEqual([]);
});

test("an acknowledged decision leaves the queue even after local submission", () => {
  const dashboard: Dashboard = {
    ...emptyDashboard,
    pending_actions: [{ ...action, request_id, state: "acknowledged" }],
  };

  const submitted = new Map([[action.id, { action: "rerun" as const, requestID: request_id }]]);

  expect(decisionQueue(dashboard, submitted).actions).toEqual([]);
});

test("a re-offered rerun links the bound attempt even when the finding moves on", () => {
  const base = `https://github.com/${repository}/actions/runs/42/attempts`;
  const run = { repository, run_id: 42, run_attempt: 1 };

  const dashboard: Dashboard = {
    ...emptyDashboard,
    allowed_controls: [{ action: "rerun", subject_id: action.id, binding_hash: action.binding_hash, enabled: true }],
    pending_actions: [{ ...action, request_id, effect: { run } }],
    findings: [
      {
        id: "finding",
        kind: "failed-run",
        status: "open",
        repository,
        source_url: base + "/2",
        summary: "",
        first_seen_at: "",
        last_seen_at: "",
      },
    ],
    operations: [
      {
        ...repair,
        id: "op-apply-" + request_id,
        request_id,
        kind: "apply",
        status: "skipped",
        outcome: "skipped-no-write-credential",
        intent: { action: "rerun", subject_id: action.id, expected_binding: action.binding_hash },
      },
    ],
  };

  expect(decisionQueue(dashboard).actions).toMatchObject([{ sourceURL: base + "/1", apply: dashboard.operations[0] }]);

  for (const invalid of [
    { ...run, repository: "other/project" },
    { ...run, run_attempt: 0 },
  ]) {
    const conflicting = { ...action, effect: { run: invalid } };

    expect(decisionQueue({ ...dashboard, pending_actions: [conflicting] }).actions[0].sourceURL).toBeUndefined();
  }
});

test("only a pending revision with the same published parent and subject can be resumed", () =>
  hegel.test((tc) => {
    const id = tc.draw(gs.fromRegex("[a-z][a-z0-9-]+"));
    const original = { ...repair, id };

    const proposal = {
      ...action,
      kind: "proposal-approval",
      request_id,
      operation_id: id,
      state: "revision-requested" as const,
    };

    const child = {
      ...repair,
      id: "op-child-" + id,
      request_id,
      status: "pending",
      lineage: { parent_operation_id: id },
    };

    const operations = tc.draw(gs.permutations([original, child]));
    const dashboard = { ...emptyDashboard, pending_actions: [proposal], operations };

    expect(decisionQueue(dashboard).actions.map((row) => row.child?.id)).toEqual([child.id]);
    expect(decisionQueue(dashboard).statusRepairs).toEqual([]);

    for (const change of [
      { request_id: "different" },
      { operation_id: id + "-other" },
      { repository: "org/different" },
      { finding_id: "different" },
    ]) {
      const conflict = { ...dashboard, pending_actions: [{ ...proposal, ...change }] };

      expect(decisionQueue(conflict).actions).toEqual([]);
    }

    const unbound = {
      ...dashboard,
      operations: [{ ...child, lineage: undefined }],
      pending_actions: [{ ...proposal, operation_id: undefined }],
    };

    expect(decisionQueue(unbound).actions).toEqual([]);
    expect(decisionQueue(unbound).statusRepairs.map((row) => row.id)).toEqual([child.id]);
  }));

test("ordinary operation IDs never imply a local submission", () => {
  const operations = ["constructor", "toString", "valueOf"].map((id) => ({ ...repair, id }));

  expect(queueFor(operations).statusRepairs).toEqual(operations);
});
