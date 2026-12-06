import type { PublicEvidence, SnapshotOperation } from "@monitor/lib/dashboard-types";

export type AgentRun = {
  id: string;
  title: string;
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

      const title =
        kind === "classify" ? `Classification · Job ${scope.slice(4)}` : `Repair · Round ${file.ref.iteration}`;

      return {
        id: `${op.id}/${file.event_id}/${file.ref.name}`,
        title: retry ? `${title} · Retry` : title,
        repository: op.subject?.repository ?? "",
        operation: op.id,
        updated: op.updated_at,
        kind,
        file,
        prompt: prompts.get(`${file.event_id}/${scope}-prompt.txt`),
      };
    });
};
