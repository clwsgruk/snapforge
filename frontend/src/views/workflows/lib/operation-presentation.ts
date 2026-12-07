import type { OperationPhase, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { repositoryName } from "@monitor/lib/repository";

export type Tone = "success" | "error" | "warning" | "information";

const kindTitles: Record<SnapshotOperation["kind"], string> = {
  scan: "Scan",
  classify: "Classification",
  repair: "Repair",
  decision: "Decision",
  apply: "Apply",
  measure: "Measure",
};

const outcomeLabels = new Map([
  ["validated", "Validated"],
  ["repair-evidence-withheld", "Repair evidence withheld"],
  ["no-change", "No change needed"],
  ["no-patch", "No patch"],
  ["validation-exhausted", "Validation failed"],
  ["time-budget-exhausted", "Time budget exhausted"],
  ["agent-image-pull-failed", "Agent image pull failed"],
  ["provider-key-missing", "Provider key missing"],
  ["provider-unavailable", "Provider unavailable"],
  ["provider-refusal", "Provider refused"],
  ["validator-unavailable", "Validator unavailable"],
  ["skipped-no-write-credential", "Skipped: no write credential"],
  ["worker-error", "Worker error"],
  ["timed-out", "Timed out"],
  ["interrupted", "Interrupted"],
  ["cancelled", "Cancelled"],
  ["outcome-unknown", "Outcome unknown"],
  ["scan-incomplete", "Scan incomplete"],
  ["inventory-unavailable", "Inventory unavailable"],
]);

export const humanize = (value: string): string => {
  const words = value.replaceAll(/[._-]+/g, " ").trim();

  return words ? words[0].toUpperCase() + words.slice(1) : "Not recorded";
};

export const operationTitle = (operation: Pick<SnapshotOperation, "kind">): string => kindTitles[operation.kind];

export const operationReason = (operation: SnapshotOperation): string | undefined => {
  if (
    operation.kind === "repair" &&
    operation.outcome === "worker-error" &&
    operation.reason === "worker step outcome failure: operation envelope is empty"
  ) {
    const noAttempts = operation.budget?.used_iterations === 0 && !operation.attempts?.length;

    return noAttempts
      ? "The worker exited before it could report a result. No repair attempts were recorded. The repair job log contains the original error."
      : "The worker exited before it could report a result. The repair job log contains the original error.";
  }

  return operation.reason;
};

export const operationLabel = (operation: SnapshotOperation): string => {
  if (operation.kind === "repair" && operation.outcome === "worker-error") return "Repair worker failed";

  const label =
    operation.label ||
    (operation.outcome ? outcomeLabels.get(operation.outcome) : undefined) ||
    humanize(operation.outcome ?? operation.status);

  const terminal = ["succeeded", "failed", "skipped", "cancelled", "unknown"].includes(operation.status);

  if (operation.label || operation.kind !== "repair") return label;

  if (!operation.budget || !terminal) return label;

  return `${label} · ${operation.attempts?.length ?? 0} of ${operation.budget.max_iterations} attempts`;
};

export const repairStagingLabel = (operation: SnapshotOperation): string | undefined => {
  if (operation.kind !== "repair" || operation.outcome !== "validated") return undefined;

  if (operation.receipts?.some((receipt) => receipt.effect === "staging")) return "Staged for operator review";

  const stage = operation.phases.filter((phase) => phase.step === "staging").at(-1);

  if (stage?.status === "failure") return "Staging failed";

  if (stage?.status === "skipped") return "Staging skipped because the target write credential is absent";

  return operation.owner ? "Awaiting staging" : undefined;
};

export const operationScope = (operation: SnapshotOperation): string =>
  operation.subject?.repository ? repositoryName(operation.subject.repository) : "Controller repository";

export const operationTone = (operation: SnapshotOperation): Tone => {
  if (operation.status === "failed") return "error";

  if (operation.status === "succeeded") return "success";

  if (operation.status === "cancelled" || operation.status === "unknown") return "warning";

  return "information";
};

export const phaseTone = (status: OperationPhase["status"]): Tone => {
  if (status === "failure") return "error";

  if (status === "success") return "success";

  if (status === "cancelled" || status === "skipped") return "warning";

  return "information";
};
