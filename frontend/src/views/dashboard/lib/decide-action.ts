import type { ActionItem } from "@monitor/lib/dashboard-types";

export type DecisionInput = {
  state: ActionItem["state"];
  guidance?: string;
  disposition?: "transient" | "non-transient";
};

export const decideAction = async (item: ActionItem, csrfToken: string, decision: DecisionInput): Promise<void> => {
  const response = await fetch(`/api/v1/actions/${encodeURIComponent(item.id)}/decision`, {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", "X-CSRF-Token": csrfToken },
    body: JSON.stringify({ nonce: item.nonce, binding_hash: item.binding_hash, ...decision }),
  });

  if (!response.ok) {
    const body: unknown = await response.json().catch(() => null);

    const message =
      typeof body === "object" && body !== null && "error" in body && typeof body.error === "string"
        ? body.error
        : `Decision failed with HTTP ${response.status}.`;

    throw new Error(message);
  }
};
