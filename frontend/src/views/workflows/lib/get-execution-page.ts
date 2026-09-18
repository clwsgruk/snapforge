import type { ExecutionPage } from "@monitor/lib/dashboard-types";

const isRecord = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null;

const isExecutionPage = (value: unknown): value is ExecutionPage =>
  isRecord(value) &&
  Array.isArray(value.runs) &&
  typeof value.page === "number" &&
  typeof value.page_size === "number" &&
  typeof value.has_previous === "boolean" &&
  typeof value.has_next === "boolean";

export const getExecutionPage = async (view: string, page: number, signal?: AbortSignal): Promise<ExecutionPage> => {
  const params = new URLSearchParams({ view, page: String(page), page_size: "10" });
  const response = await fetch(`/api/v1/executions?${params}`, { headers: { Accept: "application/json" }, signal });

  if (!response.ok) {
    const body: unknown = await response.json().catch(() => null);
    const message = isRecord(body) && typeof body.error === "string" ? body.error : undefined;

    throw new Error(message ?? `Execution history request failed (${response.status})`);
  }

  const body: unknown = await response.json();

  if (!isExecutionPage(body)) throw new Error("Execution history response was invalid.");

  return body;
};
