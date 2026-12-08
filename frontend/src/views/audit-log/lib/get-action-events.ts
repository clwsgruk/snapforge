import { withRevision } from "@monitor/app/revision-url";
import type { ActionEventPage } from "@monitor/lib/dashboard-types";
import { isBoolean, isJsonObject, isNumber, type JsonValue } from "@monitor/lib/json";
import { pageSize } from "@monitor/lib/pagination";

const isActionEventPage = (value: JsonValue): value is ActionEventPage =>
  isJsonObject(value) &&
  Array.isArray(value.events) &&
  isNumber(value.page) &&
  isNumber(value.page_size) &&
  isBoolean(value.has_previous) &&
  isBoolean(value.has_next) &&
  isJsonObject(value.facets) &&
  Array.isArray(value.facets.repositories) &&
  Array.isArray(value.facets.actions) &&
  Array.isArray(value.facets.actors);

export type ActionEventFilters = {
  repository: string;
  action: string;
  actor: string;
  actor_type: string;
  from: string;
  to: string;
};

export const getActionEvents = async (
  filters: ActionEventFilters,
  page: number,
  signal: AbortSignal,
): Promise<ActionEventPage> => {
  const query = new URLSearchParams({ page: String(page), page_size: String(pageSize) });

  if (filters.repository) query.set("repository", filters.repository);

  if (filters.action) query.set("action", filters.action);

  if (filters.actor) query.set("actor", filters.actor);

  if (filters.actor_type) query.set("actor_type", filters.actor_type);

  if (filters.from) query.set("from", `${filters.from}T00:00:00Z`);

  if (filters.to) query.set("to", `${filters.to}T23:59:59.999999999Z`);

  const response = await fetch(withRevision(`/api/v1/action-events?${query}`), { signal });

  if (!response.ok) throw new Error(`Action history request failed with HTTP ${response.status}.`);

  const body: JsonValue = await response.json();

  if (!isActionEventPage(body)) throw new Error("Action history response was invalid.");

  return body;
};
