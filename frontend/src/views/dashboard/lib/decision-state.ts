import type {
  Dashboard,
  OperatorControlAction,
  SnapshotControl,
  SnapshotOperation,
} from "@monitor/lib/dashboard-types";

export type Submission = { requestID: string; action: OperatorControlAction };
type RequestOptions = { guidance?: string; resume?: string };
export type DecisionRequests = {
  busy: ReadonlySet<string>;
  submissions: ReadonlyMap<string, Submission>;
  error: { subjectID: string; message: string } | null;
  send: (verb: OperatorControlAction, subjectID: string, binding: string, options?: RequestOptions) => Promise<void>;
};

export const controlFor = (
  controls: SnapshotControl[],
  action: OperatorControlAction,
  subjectID: string,
  binding = "",
): SnapshotControl | undefined =>
  controls.find(
    (control) =>
      control.action === action && (control.subject_id ?? "") === subjectID && (control.binding_hash ?? "") === binding,
  );

export const outcomeFor = (
  operations: SnapshotOperation[],
  requestID: string | undefined,
): SnapshotOperation | undefined => {
  if (!requestID) return undefined;

  const matching = operations.filter((operation) => operation.request_id === requestID);
  const terminal = matching.filter((operation) => operation.status !== "pending" && operation.status !== "running");
  const effect = terminal.find((operation) => operation.kind === "apply" || operation.kind === "repair");

  return effect ?? terminal.find((operation) => operation.outcome !== "approved");
};

export const decisionToken = (dashboard: Dashboard, busy: ReadonlySet<string>, subjectID: string): string | undefined =>
  busy.has(subjectID) ? undefined : dashboard.csrf_token;
