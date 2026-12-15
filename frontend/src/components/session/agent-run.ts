import type { PublicEvidence, SnapshotOperation } from "@monitor/lib/dashboard-types";

export type AgentRun = {
  id: string;
  context: string;
  title: string;
  job?: string;
  operation: string;
  repository: string;
  updated: string;
  kind: "classify" | "repair";
  file: PublicEvidence;
  prompt?: PublicEvidence;
};

export const sessionsFor = (op: SnapshotOperation): AgentRun[] => {
  if (op.kind !== "classify" && op.kind !== "repair") return [];

  const kind = op.kind;
  const files = op.public_evidence ?? [];

  const prompts = new Map(
    files.filter((file) => file.ref.kind === "prompt").map((file) => [`${file.event_id}/${file.ref.name}`, file]),
  );

  return files
    .filter(({ ref }) => ref.kind === "session")
    .map((file) => {
      const retry = file.ref.name.endsWith("-retry-session.json");
      const scope = file.ref.name.replace(/(?:-retry)?-session\.json$/, "");

      const context = kind === "classify" ? `Job ${scope.slice(4)}` : `Round ${file.ref.iteration}`;

      const invocation = retry ? "Retry" : "Initial";
      const repairTitle = retry ? `Repair · ${context} · Retry` : `Repair · ${context}`;

      return {
        title: kind === "classify" ? `Classification · ${invocation}` : repairTitle,
        job: kind === "classify" ? context : undefined,
        id: `${op.id}/${file.event_id}/${file.ref.name}`,
        context: retry ? `${context} · Retry` : context,
        repository: op.subject?.repository ?? "",
        operation: op.id,
        updated: op.updated_at,
        kind,
        file,
        prompt: prompts.get(`${file.event_id}/${scope}-prompt.txt`),
      };
    });
};

export const runKindLabel = (kind: AgentRun["kind"]): string => (kind === "classify" ? "Classification" : "Repair");
