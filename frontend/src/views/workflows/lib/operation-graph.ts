import type {
  OperationAttempt,
  OperationEvidence,
  OperationPhase,
  OperationRun,
  SnapshotOperation,
} from "@monitor/lib/dashboard-types";
import { attemptURL, positiveInteger, runURL } from "@monitor/lib/github-run";

export const views = ["all", "in-flight", "failed", "completed", "cancelled", "unknown"] as const;
export type OperationView = (typeof views)[number];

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
  (timestamp(right.updated_at) ?? -Infinity) - (timestamp(left.updated_at) ?? -Infinity) ||
  left.id.localeCompare(right.id);

export const newestOperations = (operations: SnapshotOperation[]): SnapshotOperation[] => {
  const ordered = [...operations];

  ordered.sort(newestFirst);

  return ordered;
};

const operationOrder = (left: SnapshotOperation, right: SnapshotOperation): number =>
  (timestamp(left.created_at) ?? Infinity) - (timestamp(right.created_at) ?? Infinity) ||
  left.id.localeCompare(right.id);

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

type WorkflowAttempt = { run: OperationRun; phases: OperationPhase[]; key: string };
type Workflow = { run: OperationRun; time: number; iteration: number; attempts: Map<number, WorkflowAttempt> };

// Rank whole runs before comparing attempts. Pairwise fallbacks for undated
// phases can otherwise give contradictory orders for three different runs.
function newestWorkflow(left: Workflow, right: Workflow): number {
  return (
    right.time - left.time ||
    right.iteration - left.iteration ||
    right.run.run_id - left.run.run_id ||
    left.run.repository.localeCompare(right.run.repository)
  );
}

export function workflowAttempts(operation: SnapshotOperation): WorkflowAttempt[] {
  const workflows = new Map<string, Workflow>();

  function add(run: OperationRun, phase?: OperationPhase): void {
    const key = JSON.stringify([run.repository, run.run_id]);

    const workflow = workflows.get(key) ?? {
      run,
      time: -Infinity,
      iteration: 0,
      attempts: new Map<number, WorkflowAttempt>(),
    };

    const previous = workflow.attempts.get(run.run_attempt);

    if (!phase && previous) return;

    const attempt = previous ?? { run, phases: [], key: key + "/" + run.run_attempt };

    const time = phase
      ? (timestamp(phase.completed_at) ?? timestamp(phase.started_at))
      : timestamp(operation.created_at);

    if (phase) attempt.phases.push(phase);

    workflow.time = Math.max(workflow.time, time ?? -Infinity);
    workflow.iteration = Math.max(workflow.iteration, phase?.iteration ?? 0);
    workflow.attempts.set(run.run_attempt, attempt);
    workflows.set(key, workflow);
  }

  for (const phase of operation.phases) add(phase.run, phase);

  if (operation.owner) add(operation.owner.run);

  const ordered = [...workflows.values()];

  ordered.sort(newestWorkflow);

  return ordered.flatMap(({ attempts }) => {
    const entries = [...attempts.values()];

    entries.sort((a, b) => b.run.run_attempt - a.run.run_attempt);

    return entries;
  });
}

export const latestActionsRunURL = (operation: SnapshotOperation): string | undefined => {
  const latest = workflowAttempts(operation).at(0);

  return latest && actionsRunURL(latest.run);
};

export const evidenceURL = (
  evidence: OperationEvidence,
  operation: SnapshotOperation,
  now: Date,
  controllerRepository?: string,
): string | undefined => {
  if (!controllerRepository) return undefined;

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
