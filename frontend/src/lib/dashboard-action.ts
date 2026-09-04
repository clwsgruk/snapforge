import type { ActionItem } from "@monitor/lib/dashboard-types";

export type DecisionInput = {
  state: ActionItem["state"];
  guidance?: string;
  disposition?: "transient" | "non-transient";
};

const responseError = async (response: Response, fallback: string): Promise<Error> => {
  const body: unknown = await response.json().catch(() => null);
  if (typeof body === "object" && body !== null && "error" in body && typeof body.error === "string") {
    return new Error(body.error);
  }
  return new Error(fallback);
};

export const decideAction = async (item: ActionItem, csrfToken: string, decision: DecisionInput): Promise<void> => {
  const response = await fetch(`/api/v1/actions/${encodeURIComponent(item.id)}/decision`, {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", "X-CSRF-Token": csrfToken },
    body: JSON.stringify({ nonce: item.nonce, binding_hash: item.binding_hash, ...decision }),
  });
  if (!response.ok) {
    throw await responseError(response, `Decision failed with HTTP ${response.status}.`);
  }
};

export const cancelExecution = async (id: string, csrfToken: string): Promise<void> => {
  const response = await fetch(`/api/v1/executions/${encodeURIComponent(id)}/cancel`, {
    method: "POST",
    credentials: "same-origin",
    headers: { "X-CSRF-Token": csrfToken },
  });
  if (!response.ok) {
    throw await responseError(response, `Cancellation failed with HTTP ${response.status}.`);
  }
};

export const rerunGitHubWorkflow = async (id: string, csrfToken: string): Promise<string> => {
  const response = await fetch(`/api/v1/executions/${encodeURIComponent(id)}/rerun`, {
    method: "POST",
    credentials: "same-origin",
    headers: { "X-CSRF-Token": csrfToken },
  });
  if (!response.ok) {
    throw await responseError(response, `Rerun failed with HTTP ${response.status}.`);
  }
  const result: unknown = await response.json();
  if (
    typeof result !== "object" ||
    result === null ||
    !("execution_id" in result) ||
    typeof result.execution_id !== "string"
  ) {
    throw new Error("Rerun response did not include an execution ID.");
  }
  return result.execution_id;
};
