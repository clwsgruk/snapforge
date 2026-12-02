import type {
  OperationAttempt,
  OperationEvidence,
  OperationPhase,
  OperationReceipt,
  OperationRun,
  SnapshotOperation,
} from "@monitor/lib/dashboard-types";
import { defaultControllerRepository } from "@monitor/lib/repository";

export type OperationView = "all" | "in-flight" | "failed" | "completed" | "cancelled" | "unknown";

const repositoryPattern = /^[A-Za-z0-9][A-Za-z0-9_.-]*\/[A-Za-z0-9][A-Za-z0-9_.-]*$/;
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

export const newestOperations = (operations: SnapshotOperation[]): SnapshotOperation[] =>
  operations.reduce<SnapshotOperation[]>((ordered, operation) => {
    const index = ordered.findIndex((candidate) => newestFirst(operation, candidate) < 0);

    if (index < 0) return [...ordered, operation];

    return [...ordered.slice(0, index), operation, ...ordered.slice(index)];
  }, []);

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

  while (true) {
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

const positiveInteger = (value: number | undefined): value is number =>
  value !== undefined && Number.isSafeInteger(value) && value > 0;

const attemptURL = (repository: string, runID: number, runAttempt: number): string | undefined => {
  if (!repositoryPattern.test(repository) || !positiveInteger(runID) || !positiveInteger(runAttempt)) return undefined;

  return `https://github.com/${repository}/actions/runs/${runID}/attempts/${runAttempt}`;
};

export const actionsRunURL = (run: OperationRun): string | undefined =>
  attemptURL(run.repository, run.run_id, run.run_attempt);

export const actionsJobURL = (phase: OperationPhase): string | undefined => {
  const { run } = phase;

  if (
    !repositoryPattern.test(run.repository) ||
    !positiveInteger(run.run_id) ||
    !positiveInteger(run.run_attempt) ||
    !positiveInteger(run.job_id)
  )
    return undefined;

  return `https://github.com/${run.repository}/actions/runs/${run.run_id}/job/${run.job_id}`;
};

export const operationExternalURL = (value: string | undefined): string | undefined => {
  if (!value) return undefined;

  try {
    const url = new URL(value);

    if (url.protocol !== "https:" || url.host !== "github.com" || url.username || url.password) return undefined;

    const query = new URLSearchParams();

    for (const [key, parameter] of url.searchParams) {
      if (key === "pr" && /^[0-9]{1,10}$/.test(parameter)) query.append(key, parameter);

      if (key === "check_suite_focus" && parameter === "true") query.append(key, parameter);
    }

    url.search = query.toString();

    return url.href;
  } catch {
    return undefined;
  }
};

export const latestActionsRunURL = (operation: SnapshotOperation): string | undefined => {
  const latest = operation.phases.reduce<OperationPhase | undefined>((selected, phase) => {
    if (!selected) return phase;

    if (phase.run.run_attempt !== selected.run.run_attempt)
      return phase.run.run_attempt > selected.run.run_attempt ? phase : selected;

    const phaseTime = phase.completed_at ?? phase.started_at ?? "";
    const selectedTime = selected.completed_at ?? selected.started_at ?? "";
    const timeOrder = phaseTime.localeCompare(selectedTime);

    if (timeOrder !== 0) return timeOrder > 0 ? phase : selected;

    return phase.run.run_id >= selected.run.run_id ? phase : selected;
  }, undefined);

  const run = latest?.run ?? operation.owner?.run;

  return run ? actionsRunURL(run) : undefined;
};

export const evidenceURL = (
  evidence: OperationEvidence,
  operation: SnapshotOperation,
  now: Date = new Date(),
  controllerRepository = defaultControllerRepository,
): string | undefined => {
  const sources = operation.phases.filter(
    (phase) =>
      phase.run.repository === controllerRepository &&
      phase.run.run_id === evidence.run_id &&
      phase.run.run_attempt === evidence.run_attempt,
  );

  const expiresAt = timestamp(evidence.expires_at);

  if (
    sources.length === 0 ||
    !repositoryPattern.test(controllerRepository) ||
    !positiveInteger(evidence.run_id) ||
    !positiveInteger(evidence.run_attempt) ||
    !positiveInteger(evidence.artifact_id) ||
    !evidence.redacted ||
    expiresAt === undefined ||
    expiresAt <= now.getTime()
  )
    return undefined;

  return `https://github.com/${controllerRepository}/actions/runs/${evidence.run_id}/artifacts/${evidence.artifact_id}`;
};

export const receiptRunURL = (receipt: OperationReceipt): string | undefined =>
  receipt.target_run
    ? attemptURL(receipt.target_run.repository, receipt.target_run.run_id, receipt.target_run.run_attempt)
    : undefined;

export const receiptURL = (receipt: OperationReceipt): string | undefined => {
  const url = operationExternalURL(receipt.url);

  if (!url || !repositoryPattern.test(receipt.repository)) return undefined;

  const repositoryPath = `/${receipt.repository}`;
  const pathname = new URL(url).pathname;

  return pathname === repositoryPath || pathname.startsWith(`${repositoryPath}/`) ? url : undefined;
};
