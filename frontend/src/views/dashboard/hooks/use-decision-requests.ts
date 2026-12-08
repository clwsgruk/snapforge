import { useRef, useState } from "react";

import type {
  Dashboard,
  OperatorControlAction,
  SnapshotControl,
  SnapshotOperation,
} from "@monitor/lib/dashboard-types";
import { newActionRequestID, submitAction, type ActionRequest } from "@monitor/lib/submit-action";

type Submission = { requestID: string; action: OperatorControlAction; previousID?: string };
type RequestOptions = { guidance?: string; resume?: string };
export type DecisionRequests = {
  busy: ReadonlySet<string>;
  submissions: Partial<Record<string, Submission>>;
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

const decisionToken = (dashboard: Dashboard, busy: ReadonlySet<string>, subjectID: string): string | undefined =>
  dashboard.mutations_enabled && !busy.has(subjectID) ? dashboard.csrf_token : undefined;

export type DecisionRequestState = {
  requestID?: string;
  submission?: Submission;
  outcome?: SnapshotOperation;
  canSend: boolean;
};

export const decisionRequestState = (
  dashboard: Dashboard,
  requests: DecisionRequests,
  subjectID: string,
  publishedRequestID?: string,
): DecisionRequestState => {
  const submission = requests.submissions[subjectID];
  const requestID = submission?.requestID ?? publishedRequestID;

  return {
    submission,
    requestID,
    outcome: outcomeFor(dashboard.operations, requestID),
    canSend: Boolean(decisionToken(dashboard, requests.busy, subjectID)),
  };
};

export const useDecisionRequests = (dashboard: Dashboard, onChanged: () => void): DecisionRequests => {
  const requestIDs = useRef(new Map<string, string>());
  const pending = useRef(new Set<string>());
  const [busy, setBusy] = useState(new Set<string>());
  const [submitted, setSubmissions] = useState<Record<string, Submission>>({});
  const [error, setError] = useState<DecisionRequests["error"]>(null);

  // A later published decision for this card supersedes this browser's submission.
  const submissions: DecisionRequests["submissions"] = Object.fromEntries(
    Object.entries(submitted).filter(([id, entry]) => {
      const currentID = dashboard.pending_actions.find((item) => item.id === id)?.request_id;

      return !currentID || currentID === entry.previousID || currentID === entry.requestID;
    }),
  );

  const send: DecisionRequests["send"] = async (verb, subjectID, binding, options = {}) => {
    const token = decisionToken(dashboard, pending.current, subjectID);

    if (!token) return;

    const previous = submissions[subjectID];

    if (
      !options.resume &&
      (!controlFor(dashboard.allowed_controls, verb, subjectID, binding)?.enabled ||
        (previous && (verb === "retry" || !outcomeFor(dashboard.operations, previous.requestID))))
    )
      return;

    const key = `${subjectID}:${verb}`;
    const requestID = options.resume ?? requestIDs.current.get(key) ?? newActionRequestID();

    if (!options.resume) requestIDs.current.set(key, requestID);

    pending.current.add(subjectID);
    setBusy(new Set(pending.current));
    setError(null);

    try {
      const request: ActionRequest = {
        request_id: requestID,
        action: verb,
        subject_id: subjectID,
        expected_binding: binding,
      };

      if (options.resume) request.reconcile = true;

      if (verb === "revise" && options.guidance?.trim()) request.guidance = options.guidance.trim();

      await submitAction(request, token);

      if (!options.resume) {
        const previousID = dashboard.pending_actions.find((item) => item.id === subjectID)?.request_id;

        setSubmissions((current) => ({ ...current, [subjectID]: { requestID, action: verb, previousID } }));
        requestIDs.current.delete(key);
      }

      onChanged();
    } catch (caught) {
      setError({
        subjectID,
        message: caught instanceof Error ? caught.message : "The request could not be submitted.",
      });
    } finally {
      pending.current.delete(subjectID);
      setBusy(new Set(pending.current));
    }
  };

  return { busy, submissions, error, send };
};
