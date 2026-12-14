import type {
  OperationAttempt,
  OperationEvidence,
  OperationPhase,
  OperationReceipt,
  OperationRun,
  SnapshotOperation,
} from "@monitor/lib/dashboard-types";
import { attemptURL, positiveInteger, repositoryPattern, runURL } from "@monitor/lib/github-run";
import { githubURL } from "@monitor/lib/github-url";
import { defaultControllerRepository } from "@monitor/lib/repository";

export type OperationView = "all" | "in-flight" | "failed" | "completed" | "cancelled" | "unknown";

const views: OperationView[] = ["all", "in-flight", "failed", "completed", "cancelled", "unknown"];

export const isOperationView = (value: string | null): value is OperationView =>
  value !== null && views.some((view) => view === value);

export const operationMatchesView = (operation: SnapshotOperation, view: OperationView): boolean => {
  if (view === "all") return true;

  if (view === "in-flight") return operation.status === "pending" || operation.status === "running";

  if (view === "failed") return operation.status === "failed";

  if (view === "completed") return operation.status === "succeeded" || operation.status === "skipped";

  if (view === "cancelled") return operation.status === "cancelled";

  return operation.status === "unknown" || operation.outcome === "outcome-unknown";
};

const newestFirst = (left: SnapshotOperation, right: SnapshotOperation): number =>
  right.updated_at.localeCompare(left.updated_at) || left.id.localeCompare(right.id);

export const newestOperations = (operations: SnapshotOperation[]): SnapshotOperation[] => {
  const ordered = [...operations];

  ordered.sort(newestFirst);

  return ordered;
};

const operationOrder = (left: SnapshotOperation, right: SnapshotOperation): number =>
  left.created_at.localeCompare(right.created_at) || left.id.localeCompare(right.id);

// Follow one deterministic path through a retry chain. Visited IDs make malformed
// cycles and branches safe to render without reconstructing a parent-ID tree.
export const retryLineage = (selectedID: string, operations: SnapshotOperation[]): SnapshotOperation[] => {
  const selected = operations.find((operation) => operation.id === selectedID);

  if (!selected) return [];

  const chain = [selected];
  const visited = new Set([selected.id]);
  let ancestor = selected;

  while (ancestor.lineage?.retry_of) {
    const parent = operations.find((operation) => operation.id === ancestor.lineage?.retry_of);

    if (!parent || visited.has(parent.id)) break;

    chain.unshift(parent);
    visited.add(parent.id);
    ancestor = parent;
  }

  let descendant = selected;

  for (;;) {
    const next = operations
      .filter((operation) => operation.lineage?.retry_of === descendant.id && !visited.has(operation.id))
      .reduce<SnapshotOperation | undefined>(
        (earliest, operation) => (!earliest || operationOrder(operation, earliest) < 0 ? operation : earliest),
        undefined,
      );

    if (!next) break;

    chain.push(next);
    visited.add(next.id);
    descendant = next;
  }

  return chain;
};

const timestamp = (value: string | undefined): number | undefined => {
  if (!value) return undefined;

  const parsed = Date.parse(value);

  return Number.isNaN(parsed) ? undefined : parsed;
};

const overlapsAttempt = (phase: OperationPhase, attempt: OperationAttempt): boolean => {
  const attemptStart = timestamp(attempt.started_at);
  const phaseStart = timestamp(phase.started_at);

  if (attemptStart === undefined || phaseStart === undefined) return false;

  const attemptEnd = timestamp(attempt.completed_at) ?? attemptStart;
  const phaseEnd = timestamp(phase.completed_at) ?? phaseStart;

  return phaseStart <= attemptEnd && phaseEnd >= attemptStart;
};

export const phasesForAttempt = (operation: SnapshotOperation, attempt: OperationAttempt): OperationPhase[] => {
  const explicit = operation.phases.filter((phase) => phase.iteration === attempt.iteration);

  if (explicit.length > 0) return explicit;

  return operation.phases.filter((phase) => !phase.iteration && overlapsAttempt(phase, attempt));
};

export const actionsRunURL = (run: OperationRun): string | undefined =>
  attemptURL(run.repository, run.run_id, run.run_attempt);

export const actionsJobURL = (phase: OperationPhase): string | undefined => {
  const { run } = phase;

  const base = runURL(run.repository, run.run_id);

  if (!base || !positiveInteger(run.run_attempt) || !positiveInteger(run.job_id)) return undefined;

  return `${base}/job/${run.job_id}`;
};

type WorkflowAttempt = { run: OperationRun; phases: OperationPhase[]; time: number; iteration: number; key: string };

const runKey = (run: OperationRun): string => JSON.stringify([run.repository, run.run_id, run.run_attempt]);

function newestWorkflow(left: WorkflowAttempt, right: WorkflowAttempt): number {
  // Attempt numbers are local to a workflow run. A new repair can start at
  // attempt 1 even when the prior revision needed several staging reruns.
  if (left.run.repository === right.run.repository && left.run.run_id === right.run.run_id)
    return right.run.run_attempt - left.run.run_attempt;

  if (left.time && right.time && left.time !== right.time) return right.time - left.time;

  if (left.iteration && right.iteration && left.iteration !== right.iteration) return right.iteration - left.iteration;

  return right.run.run_id - left.run.run_id;
}

export function workflowAttempts(operation: SnapshotOperation): WorkflowAttempt[] {
  const groups = new Map<string, WorkflowAttempt>();

  for (const phase of operation.phases) {
    const key = runKey(phase.run);
    const group = groups.get(key) ?? { key, run: phase.run, phases: [], time: 0, iteration: 0 };

    group.phases.push(phase);
    group.time = Math.max(group.time, timestamp(phase.completed_at ?? phase.started_at) ?? 0);
    group.iteration = Math.max(group.iteration, phase.iteration ?? 0);
    groups.set(key, group);
  }

  const owner = operation.owner?.run;

  if (owner && !groups.has(runKey(owner))) {
    const key = runKey(owner);

    groups.set(key, { key, run: owner, phases: [], time: timestamp(operation.created_at) ?? 0, iteration: 0 });
  }

  const attempts = [...groups.values()];

  attempts.sort(newestWorkflow);

  return attempts;
}

export const latestActionsRunURL = (operation: SnapshotOperation): string | undefined => {
  const latest = workflowAttempts(operation).at(0);

  return latest && actionsRunURL(latest.run);
};

export const evidenceURL = (
  evidence: OperationEvidence,
  operation: SnapshotOperation,
  now: Date = new Date(),
  controllerRepository = defaultControllerRepository,
): string | undefined => {
  const hasSource = operation.phases.some(
    (phase) =>
      phase.run.repository === controllerRepository &&
      phase.run.run_id === evidence.run_id &&
      phase.run.run_attempt === evidence.run_attempt,
  );

  if (!hasSource || !evidence.redacted) return undefined;

  const base = runURL(controllerRepository, evidence.run_id);

  if (!base || !positiveInteger(evidence.run_attempt) || !positiveInteger(evidence.artifact_id)) return undefined;

  const expiresAt = timestamp(evidence.expires_at);

  if (expiresAt === undefined || expiresAt <= now.getTime()) return undefined;

  return `${base}/artifacts/${evidence.artifact_id}`;
};

export const receiptRunURL = (receipt: OperationReceipt): string | undefined =>
  receipt.target_run
    ? attemptURL(receipt.target_run.repository, receipt.target_run.run_id, receipt.target_run.run_attempt)
    : undefined;

export const receiptURL = (receipt: OperationReceipt): string | undefined => {
  const url = githubURL(receipt.url);

  if (!url || !repositoryPattern.test(receipt.repository)) return undefined;

  const repositoryPath = `/${receipt.repository}`;
  const pathname = new URL(url).pathname;

  return pathname === repositoryPath || pathname.startsWith(`${repositoryPath}/`) ? url : undefined;
};
