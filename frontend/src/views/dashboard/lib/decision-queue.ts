import type { Dashboard, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { controlFor, type DecisionRequests } from "@monitor/views/dashboard/hooks/use-decision-requests";

const isUnresolvedChild = (item: SnapshotOperation): boolean => {
  if (item.kind === "repair") return item.status === "pending" && item.phases.length === 0;

  // Only the operator's own apply reservation can be resumed from a decision card.
  if (item.kind !== "apply" || !item.intent || item.id !== `op-apply-${item.request_id}`) return false;

  return !item.outcome || ["outcome-unknown", "timed-out", "interrupted", "cancelled"].includes(item.outcome);
};

export type DecisionQueue = {
  actions: Dashboard["pending_actions"];
  unresolved: Map<string | undefined, SnapshotOperation>;
  retryOperations: SnapshotOperation[];
  pendingRetries: Map<string | undefined, string | undefined>;
};

export const decisionQueue = (
  dashboard: Dashboard,
  repairs: SnapshotOperation[],
  submissions: DecisionRequests["submissions"],
): DecisionQueue => {
  const controls = dashboard.allowed_controls;
  const operations = dashboard.operations;

  const unresolved = new Map(
    operations.filter((item) => item.request_id && isUnresolvedChild(item)).map((item) => [item.request_id, item]),
  );

  const offeredBindings = new Map(controls.map((control) => [control.subject_id, control.binding_hash]));

  const automaticRequests = new Set(
    operations
      .filter((item) => item.kind === "apply" && item.id.startsWith("op-auto-apply-"))
      .map((item) => item.request_id),
  );

  const actions = dashboard.pending_actions.filter(
    (action) =>
      (action.state === "pending" && offeredBindings.get(action.id) === action.binding_hash) ||
      (action.state === "submitted" && !automaticRequests.has(action.request_id)) ||
      action.state === "approved" ||
      unresolved.has(action.request_id) ||
      Boolean(submissions[action.id]),
  );

  const pendingRetries = new Map(
    operations
      .filter(
        (item) => item.kind === "decision" && item.outcome === "retry-requested" && unresolved.has(item.request_id),
      )
      .map((item) => [item.intent?.subject_id, item.request_id]),
  );

  const retryOperations = repairs.filter(
    (repair) => controlFor(controls, "retry", repair.id) || submissions[repair.id] || pendingRetries.has(repair.id),
  );

  return { actions, unresolved, retryOperations, pendingRetries };
};
