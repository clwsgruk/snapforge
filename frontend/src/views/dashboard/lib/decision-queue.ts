import type {
  Dashboard,
  PendingSnapshotAction,
  SnapshotControl,
  SnapshotOperation,
} from "@monitor/lib/dashboard-types";
import { attemptURL } from "@monitor/lib/github-run";
import { githubURL } from "@monitor/lib/github-url";
import { controlFor, type Submission } from "@monitor/views/dashboard/lib/decision-state";

const isUnresolvedChild = (item: SnapshotOperation): boolean => {
  if (item.kind === "repair") return item.status === "pending" && item.phases.length === 0;

  // Only the operator's own apply reservation can be resumed from a decision card.
  if (item.kind !== "apply" || !item.intent || item.id !== `op-apply-${item.request_id}`) return false;

  return !item.outcome || ["outcome-unknown", "timed-out", "interrupted", "cancelled"].includes(item.outcome);
};

const retiredRepairs = (
  operations: SnapshotOperation[],
  pendingRetries: Map<string, SnapshotOperation>,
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

export type ActionRow = {
  action: PendingSnapshotAction;
  child?: SnapshotOperation;
  parent?: SnapshotOperation;
  apply?: SnapshotOperation;
  sourceURL?: string;
};

export type RetryRow = {
  operation: SnapshotOperation;
  child?: SnapshotOperation;
  retry?: SnapshotControl;
  dismiss?: SnapshotControl;
};

export type DecisionQueue = {
  statusRepairs: SnapshotOperation[];
  actions: ActionRow[];
  retryOperations: RetryRow[];
  recorded?: ActionRow;
};

const actionSource = (action: PendingSnapshotAction, dashboard: Dashboard): string | undefined => {
  const run = action.effect?.run;
  const bound = action.review?.failure_url ?? action.effect?.workflow_url;

  if (run) {
    const attempt = attemptURL(run.repository, run.run_id, run.run_attempt);

    if (run.repository !== action.repository || (bound !== undefined && bound !== attempt)) return undefined;

    return attempt;
  }

  const url = githubURL(
    bound ??
      dashboard.findings.find((item) => item.id === action.finding_id && item.repository === action.repository)
        ?.source_url,
  );

  return url?.startsWith(`https://github.com/${action.repository}/`) ? url : undefined;
};

const matchesAction = (item: SnapshotOperation, action: PendingSnapshotAction): boolean => {
  const subject = item.subject;

  return (
    (!subject?.repository || subject.repository === action.repository) &&
    (!subject?.finding_id || subject.finding_id === action.finding_id) &&
    (!subject?.action_id || subject.action_id === action.id)
  );
};

type RequestIndex = {
  applies: Map<string, SnapshotOperation>;
  unresolved: Map<string, SnapshotOperation>;
  pendingRetries: Map<string, SnapshotOperation>;
};

const requestIndex = (operations: SnapshotOperation[]): RequestIndex => {
  const applies = new Map<string, SnapshotOperation>();
  const unresolved = new Map<string, SnapshotOperation>();
  const pendingRetries = new Map<string, SnapshotOperation>();

  for (const item of operations) {
    if (!item.request_id) continue;

    if (item.kind === "apply") applies.set(item.request_id, item);

    if (isUnresolvedChild(item)) unresolved.set(item.request_id, item);
  }

  for (const item of operations) {
    if (item.kind !== "decision" || item.outcome !== "retry-requested" || !item.intent) continue;

    const child = item.request_id ? unresolved.get(item.request_id) : undefined;

    if (child?.lineage?.retry_of === item.intent.subject_id) pendingRetries.set(item.intent.subject_id, child);
  }

  return { applies, unresolved, pendingRetries };
};

export const decisionQueue = (
  dashboard: Dashboard,
  submissions: ReadonlyMap<string, Submission> = new Map<string, Submission>(),
  selectedID?: string | null,
): DecisionQueue => {
  const { allowed_controls: controls, operations } = dashboard;
  const byID = new Map(operations.map((item) => [item.id, item]));
  const { applies, unresolved, pendingRetries } = requestIndex(operations);
  const retired = retiredRepairs(operations, pendingRetries);
  const represented = new Set<string>();
  const actions: ActionRow[] = [];
  let recorded: ActionRow | undefined;

  for (const action of dashboard.pending_actions) {
    const local = submissions.get(action.id);
    const requestID = local?.requestID ?? action.request_id;
    const effect = requestID ? applies.get(requestID) : undefined;

    const apply =
      effect?.intent?.subject_id === action.id &&
      effect.intent.expected_binding === action.binding_hash &&
      matchesAction(effect, action)
        ? effect
        : undefined;

    const owner = action.operation_id ? byID.get(action.operation_id) : undefined;
    const parent = owner && matchesAction(owner, action) ? owner : undefined;
    const pending = action.request_id ? unresolved.get(action.request_id) : undefined;

    const revision =
      pending?.kind === "repair" &&
      Boolean(action.operation_id) &&
      pending.lineage?.parent_operation_id === action.operation_id &&
      matchesAction(pending, action);

    const child = revision || pending === apply ? pending : undefined;
    const retiredProposal = parent && action.kind === "proposal-approval" && retired.has(parent.id);

    const offered =
      action.state === "pending" &&
      controls.some((control) => control.subject_id === action.id && control.binding_hash === action.binding_hash);

    const submitted = action.state === "submitted" && !effect?.id.startsWith("op-auto-apply-");
    const unpublished = local && local.requestID !== action.request_id;

    const outstanding = submitted || action.state === "approved" || unpublished;

    if (!child && (retiredProposal || (!offered && !outstanding))) {
      if (action.id === selectedID && action.request_id) recorded = { action, apply };

      continue;
    }

    actions.push({ action, parent, child, apply, sourceURL: actionSource(action, dashboard) });

    if (parent) represented.add(parent.id);

    if (child) represented.add(child.id);
  }

  const repairs = operations.filter((item) => item.kind === "repair" && !retired.has(item.id));
  const retryOperations: RetryRow[] = [];

  for (const operation of repairs) {
    const retry = controlFor(controls, "retry", operation.id);
    const child = pendingRetries.get(operation.id);

    if (represented.has(operation.id) || (!retry && !submissions.has(operation.id) && !child)) continue;

    retryOperations.push({ operation, child, retry, dismiss: controlFor(controls, "dismiss", operation.id) });
    represented.add(operation.id);

    if (child) represented.add(child.id);
  }

  const statusRepairs = repairs.filter((repair) => !represented.has(repair.id));

  return { actions, retryOperations, statusRepairs, recorded };
};
