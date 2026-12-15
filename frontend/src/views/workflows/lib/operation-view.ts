import type { SnapshotOperation } from "@monitor/lib/dashboard-types";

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
