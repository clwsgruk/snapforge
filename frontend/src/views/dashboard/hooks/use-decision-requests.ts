import { useRef, useState } from "react";

import type { Dashboard } from "@monitor/lib/dashboard-types";
import { newActionRequestID, submitAction, type ActionRequest } from "@monitor/lib/submit-action";
import {
  controlFor,
  decisionToken,
  outcomeFor,
  type DecisionRequests,
  type Submission,
} from "@monitor/views/dashboard/lib/decision-state";

const nextRequest = (
  intent: Omit<ActionRequest, "request_id">,
  uncertain?: ActionRequest,
): ActionRequest | undefined => {
  if (uncertain) {
    const sameAction = uncertain.action === intent.action && uncertain.subject_id === intent.subject_id;

    if (sameAction && uncertain.expected_binding === intent.expected_binding && uncertain.guidance === intent.guidance)
      return uncertain;

    if (
      !window.confirm(
        `The earlier ${uncertain.action} request (${uncertain.request_id}) may still be running. Check its status in Operations before continuing. Submit the changed decision as a new request?`,
      )
    )
      return undefined;
  }

  return { ...intent, request_id: newActionRequestID() };
};

type LocalRequest = { request: ActionRequest; previousID?: string; failed?: boolean };

export const useDecisionRequests = (dashboard: Dashboard, onChanged: () => void): DecisionRequests => {
  const pending = useRef(new Set<string>());
  const [busy, setBusy] = useState(new Set<string>());
  const [local, setLocal] = useState(new Map<string, LocalRequest>());
  const [error, setError] = useState<DecisionRequests["error"]>(null);

  // Discard published requests permanently, even if a later snapshot rotates the records out.
  const outstanding = [...local].filter(([id, { request, previousID }]) => {
    const currentID = dashboard.pending_actions.find((item) => item.id === id)?.request_id;

    return (!currentID || currentID === previousID) && !outcomeFor(dashboard.operations, request.request_id);
  });

  if (outstanding.length !== local.size) {
    const next = new Map(outstanding);

    setLocal(next);

    if (error && !next.has(error.subjectID)) setError(null);
  }

  const submissions = new Map<string, Submission>();

  for (const [id, { request, failed }] of outstanding) {
    if (!failed) submissions.set(id, { requestID: request.request_id, action: request.action });
  }

  const send: DecisionRequests["send"] = async (verb, subjectID, binding, options = {}) => {
    const token = decisionToken(dashboard, pending.current, subjectID);

    if (!token) return;

    const control = controlFor(dashboard.allowed_controls, verb, subjectID, binding);

    if (!options.resume && (submissions.has(subjectID) || !control?.enabled)) return;

    const previousID = dashboard.pending_actions.find((item) => item.id === subjectID)?.request_id;

    const intent = {
      action: verb,
      subject_id: subjectID,
      expected_binding: binding,
      guidance: verb === "revise" ? options.guidance?.trim() || undefined : undefined,
    };

    const request = options.resume
      ? { ...intent, request_id: options.resume, reconcile: true }
      : nextRequest(intent, local.get(subjectID)?.request);

    if (!request) return;

    pending.current.add(subjectID);
    setBusy(new Set(pending.current));
    setError(null);

    try {
      await submitAction(request, token);

      if (!options.resume) setLocal((current) => new Map(current).set(subjectID, { request, previousID }));

      onChanged();
    } catch (caught) {
      if (!options.resume)
        setLocal((current) => new Map(current).set(subjectID, { request, previousID, failed: true }));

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
