import type { ExecutionDetail } from "@monitor/lib/dashboard-types";

const isRecord = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null;
const isExecutionDetail = (value: unknown): value is ExecutionDetail =>
  isRecord(value) &&
  typeof value.id === "string" &&
  typeof value.kind === "string" &&
  typeof value.repository === "string" &&
  typeof value.status === "string" &&
  typeof value.workflow_name === "string" &&
  Array.isArray(value.steps);

export const getExecution = async (id: string, signal?: AbortSignal): Promise<ExecutionDetail> => {
  const response = await fetch(`/api/v1/executions/${encodeURIComponent(id)}`, {
    headers: { Accept: "application/json" },
    signal,
  });
  if (!response.ok) {
    const body: unknown = await response.json().catch(() => null);
    const message =
      typeof body === "object" && body !== null && "error" in body && typeof body.error === "string"
        ? body.error
        : `Execution request failed (${response.status})`;
    throw new Error(message);
  }
  const body: unknown = await response.json();
  if (!isExecutionDetail(body)) throw new Error("Execution response was invalid.");
  return body;
};
