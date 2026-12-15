import { sessionsFor, type AgentRun } from "@monitor/components/session/agent-run";
import type { OperationAttempt, PublicEvidence, SnapshotOperation } from "@monitor/lib/dashboard-types";

export type RepairRound = {
  attempt: OperationAttempt;
  source: SnapshotOperation;
  files: PublicEvidence[];
  runs: AgentRun[];
};

// Revisions copy prior attempts and phases, but the files still live on the
// producing operation. A retry starts its own numbering and has no inherited files.
function sourceFor(
  attempt: OperationAttempt,
  operation: SnapshotOperation,
  operations: SnapshotOperation[],
): SnapshotOperation {
  let source = operation;
  const seen = new Set([operation.id]);

  while (source.lineage?.parent_operation_id && !source.lineage.retry_of) {
    if (source.public_evidence?.some((file) => file.ref.iteration === attempt.iteration)) break;

    const parent = operations.find((item) => item.id === source.lineage?.parent_operation_id);

    if (!parent || parent.kind !== "repair" || seen.has(parent.id)) break;

    if (
      !operation.subject?.repository ||
      parent.subject?.repository !== operation.subject.repository ||
      parent.subject.finding_id !== operation.subject.finding_id
    )
      break;

    const previous = parent.attempts?.find((item) => item.iteration === attempt.iteration);

    if (!previous || previous.status !== attempt.status || previous.patch_digest !== attempt.patch_digest) break;

    if (previous.started_at !== attempt.started_at || previous.completed_at !== attempt.completed_at) break;

    seen.add(parent.id);
    source = parent;
  }

  return source;
}

export function visibleFiles(operation: SnapshotOperation, runs: AgentRun[]): PublicEvidence[] {
  return (
    operation.public_evidence?.filter(
      (file) => file.ref.kind !== "session" && !runs.some((run) => run.prompt === file),
    ) ?? []
  );
}

export function repairRounds(operation: SnapshotOperation, operations: SnapshotOperation[]): RepairRound[] {
  if (operation.kind !== "repair") return [];

  const attempts = [...(operation.attempts ?? [])];

  attempts.sort((a, b) => b.iteration - a.iteration);

  return attempts.map((attempt) => {
    const source = sourceFor(attempt, operation, operations);
    const runs = sessionsFor(source).filter((run) => run.file.ref.iteration === attempt.iteration);
    const files = visibleFiles(source, runs).filter((file) => file.ref.iteration === attempt.iteration);

    return { attempt, source, runs, files };
  });
}
