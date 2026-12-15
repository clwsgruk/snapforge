import { withRevision } from "@monitor/app/revision-url";
import type { OperatorControlAction } from "@monitor/lib/dashboard-types";
import { isJsonObject, isString, responseError, type JsonValue } from "@monitor/lib/json";

export type ActionRequest = {
  request_id: string;
  action: OperatorControlAction;
  subject_id?: string;
  expected_binding?: string;
  guidance?: string;
  reconcile?: boolean;
};

export const newActionRequestID = (): string => {
  if (globalThis.isSecureContext) return `req-${globalThis.crypto.randomUUID()}`;

  // Non-loopback HTTP dashboards have getRandomValues but no randomUUID.
  const bytes = globalThis.crypto.getRandomValues(new Uint8Array(16));
  const id = Array.from(bytes, (byte) => byte.toString(16).padStart(2, "0")).join("");

  return `req-${id}`;
};

export const submitAction = async (request: ActionRequest, csrfToken: string): Promise<void> => {
  const response = await fetch(withRevision("/api/v1/actions"), {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", "X-CSRF-Token": csrfToken },
    body: JSON.stringify(request),
  });

  const body: JsonValue = await response.json().catch(() => null);

  if (!response.ok) {
    throw new Error(responseError(body, `Action failed with HTTP ${response.status}.`));
  }

  if (!isJsonObject(body) || body.state !== "submitted" || !isString(body.submitted_at))
    throw new Error("Action submission response was invalid.");

  if (
    body.request_id !== request.request_id ||
    body.action !== request.action ||
    body.subject_id !== request.subject_id
  )
    throw new Error("Action submission response was invalid.");
};
