import { withRevision } from "@monitor/app/revision-url";
import type { ActionEventPage } from "@monitor/lib/dashboard-types";

const isRecord = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null;

const isActionEventPage = (value: unknown): value is ActionEventPage =>
  isRecord(value) &&
  Array.isArray(value.events) &&
  typeof value.page === "number" &&
  typeof value.page_size === "number" &&
  typeof value.has_previous === "boolean" &&
  typeof value.has_next === "boolean" &&
  isRecord(value.facets) &&
  Array.isArray(value.facets.repositories) &&
  Array.isArray(value.facets.actions) &&
  Array.isArray(value.facets.actors);

export type ActionEventFilters = {
  repository: string;
  action: string;
  actor: string;
  from: string;
  to: string;
};

export const getActionEvents = async (
  filters: ActionEventFilters,
  page: number,
  signal: AbortSignal,
): Promise<ActionEventPage> => {
  const query = new URLSearchParams({ page: String(page), page_size: "25" });

  if (filters.repository) query.set("repository", filters.repository);

  if (filters.action) query.set("action", filters.action);

  if (filters.actor) query.set("actor", filters.actor);

  if (filters.from) query.set("from", `${filters.from}T00:00:00Z`);

  if (filters.to) query.set("to", `${filters.to}T23:59:59.999999999Z`);

  const response = await fetch(withRevision(`/api/v1/action-events?${query}`), { signal });

  if (!response.ok) throw new Error(`Action history request failed with HTTP ${response.status}.`);

  const body: unknown = await response.json();

  if (!isActionEventPage(body)) throw new Error("Action history response was invalid.");

  return body;
};
