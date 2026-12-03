import { withRevision } from "@monitor/app/revision-url";
import type { OperatorControlAction } from "@monitor/lib/dashboard-types";

export type OperatorAction = OperatorControlAction;

export type ActionSubmission = {
  request_id: string;
  action: OperatorAction;
  subject_id?: string;
  state: "submitted";
  submitted_at: string;
};

export type ActionRequest = {
  request_id: string;
  action: OperatorAction;
  subject_id?: string;
  expected_binding?: string;
  guidance?: string;
  reconcile?: boolean;
};

export const newActionRequestID = (): string => `req-${globalThis.crypto.randomUUID()}`;

export const submitAction = async (request: ActionRequest, csrfToken: string): Promise<ActionSubmission> => {
  const response = await fetch(withRevision("/api/v1/actions"), {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", "X-CSRF-Token": csrfToken },
    body: JSON.stringify(request),
  });

  const body: unknown = await response.json().catch(() => null);

  if (!response.ok) {
    const message =
      typeof body === "object" && body !== null && "error" in body && typeof body.error === "string"
        ? body.error
        : `Action failed with HTTP ${response.status}.`;

    throw new Error(message);
  }

  if (
    typeof body !== "object" ||
    body === null ||
    !("request_id" in body) ||
    body.request_id !== request.request_id ||
    !("action" in body) ||
    body.action !== request.action ||
    !("state" in body) ||
    body.state !== "submitted" ||
    !("submitted_at" in body) ||
    typeof body.submitted_at !== "string" ||
    ("subject_id" in body && body.subject_id !== undefined && typeof body.subject_id !== "string")
  ) {
    throw new Error("Action submission response was invalid.");
  }

  return {
    request_id: request.request_id,
    action: request.action,
    state: "submitted",
    submitted_at: body.submitted_at,
    ...("subject_id" in body && typeof body.subject_id === "string" ? { subject_id: body.subject_id } : {}),
  };
};
