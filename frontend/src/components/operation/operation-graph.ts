import type {
  OperationAttempt,
  OperationEvidence,
  OperationPhase,
  SnapshotOperation,
} from "@monitor/lib/dashboard-types";
import { timestamp } from "@monitor/lib/format";
import { positiveInteger, runURL } from "@monitor/lib/github-run";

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
