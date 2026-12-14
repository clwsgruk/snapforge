import type { Dashboard, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { controlFor, type DecisionRequests } from "@monitor/views/dashboard/hooks/use-decision-requests";

const isUnresolvedChild = (item: SnapshotOperation): boolean => {
  if (item.kind === "repair") return item.status === "pending" && item.phases.length === 0;

  // Only the operator's own apply reservation can be resumed from a decision card.
  if (item.kind !== "apply" || !item.intent || item.id !== `op-apply-${item.request_id}`) return false;

  return !item.outcome || ["outcome-unknown", "timed-out", "interrupted", "cancelled"].includes(item.outcome);
};

const retiredRepairs = (
  operations: SnapshotOperation[],
  pendingRetries: DecisionQueue["pendingRetries"],
): Set<string> => {
  const hidden = new Set<string>();

  for (const item of operations) {
    if (item.kind === "repair" && item.pull_request_url) hidden.add(item.id);

    // A revision continues the previous repair. A retry replaces it with a fresh budget.
    if (item.kind === "repair" && item.lineage?.parent_operation_id) hidden.add(item.lineage.parent_operation_id);

    if (item.kind === "repair" && item.lineage?.retry_of && !pendingRetries.has(item.lineage.retry_of))
      hidden.add(item.lineage.retry_of);

    if (item.kind === "decision" && item.outcome === "dismissed" && item.intent?.action === "dismiss") {
      hidden.add(item.intent.subject_id);
    }
  }

  return hidden;
};

export type DecisionQueue = {
  statusRepairs: SnapshotOperation[];
  actions: Dashboard["pending_actions"];
  unresolved: Map<string | undefined, SnapshotOperation>;
  retryOperations: SnapshotOperation[];
  pendingRetries: Map<string | undefined, string | undefined>;
};

export const decisionQueue = (dashboard: Dashboard, submissions: DecisionRequests["submissions"]): DecisionQueue => {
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

  const pendingRetries = new Map(
    operations
      .filter(
        (item) => item.kind === "decision" && item.outcome === "retry-requested" && unresolved.has(item.request_id),
      )
      .map((item) => [item.intent?.subject_id, item.request_id]),
  );

  const retired = retiredRepairs(operations, pendingRetries);
  const repairs = operations.filter((item) => item.kind === "repair" && !retired.has(item.id));

  const actions = dashboard.pending_actions.filter((action) => {
    // A local submission must not keep an old proposal alive after dispatch.
    const previousProposal =
      action.kind === "proposal-approval" && action.operation_id && retired.has(action.operation_id);

    if (previousProposal && !unresolved.has(action.request_id)) return false;

    return (
      (action.state === "pending" && offeredBindings.get(action.id) === action.binding_hash) ||
      (action.state === "submitted" && !automaticRequests.has(action.request_id)) ||
      action.state === "approved" ||
      unresolved.has(action.request_id) ||
      Boolean(submissions[action.id])
    );
  });

  const represented = new Set(actions.map((action) => action.operation_id));

  for (const action of actions) represented.add(unresolved.get(action.request_id)?.id);

  const retryOperations = repairs.filter(
    (repair) =>
      !represented.has(repair.id) &&
      (controlFor(controls, "retry", repair.id) || submissions[repair.id] || pendingRetries.has(repair.id)),
  );

  for (const repair of retryOperations) {
    represented.add(repair.id);
    represented.add(unresolved.get(pendingRetries.get(repair.id))?.id);
  }

  const statusRepairs = repairs.filter((repair) => !represented.has(repair.id));

  return { actions, unresolved, retryOperations, pendingRetries, statusRepairs };
};
