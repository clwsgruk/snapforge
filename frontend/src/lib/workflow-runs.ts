import type { OperationPhase, OperationRun, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { newestFirst, timestamp } from "@monitor/lib/format";
import { attemptURL, positiveInteger, runURL } from "@monitor/lib/github-run";

export const newestOperations = (operations: SnapshotOperation[]): SnapshotOperation[] => {
  const ordered = [...operations];

  ordered.sort((a, b) => newestFirst(a.updated_at, b.updated_at) || a.id.localeCompare(b.id));

  return ordered;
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
