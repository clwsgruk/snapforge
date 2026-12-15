import { withRevision } from "@monitor/app/revision-url";
import { isActionEvent } from "@monitor/lib/action-event";
import type { ActionEventPage } from "@monitor/lib/dashboard-types";
import { isBoolean, isJsonObject, isNumber, isString, responseError, type JsonValue } from "@monitor/lib/json";
import { pageSize } from "@monitor/lib/pagination";

const isFacet = (value: JsonValue | undefined): value is string[] => Array.isArray(value) && value.every(isString);

const isPageNumber = (value: JsonValue | undefined): value is number =>
  isNumber(value) && Number.isSafeInteger(value) && value > 0;

const isActionEventPage = (value: JsonValue): value is ActionEventPage =>
  isJsonObject(value) &&
  Array.isArray(value.events) &&
  value.events.every(isActionEvent) &&
  isPageNumber(value.page) &&
  isPageNumber(value.page_size) &&
  isBoolean(value.has_previous) &&
  isBoolean(value.has_next) &&
  isJsonObject(value.facets) &&
  isFacet(value.facets.repositories) &&
  isFacet(value.facets.actions) &&
  isFacet(value.facets.actors);

export type ActionEventFilters = {
  repository: string;
  action: string;
  actor: string;
  actor_type: string;
  from: string;
  to: string;
};

export const actionEventsURL = (filters: ActionEventFilters, page: number, revision: string | null): string => {
  const query = new URLSearchParams({ page: String(page), page_size: String(pageSize) });

  for (const [key, value] of Object.entries(filters)) if (value) query.set(key, value);

  if (filters.from) query.set("from", `${filters.from}T00:00:00Z`);

  if (filters.to) query.set("to", `${filters.to}T23:59:59.999999999Z`);

  return withRevision(`/api/v1/action-events?${query}`, revision);
};

export const getActionEvents = async (url: string, signal: AbortSignal): Promise<ActionEventPage> => {
  const response = await fetch(url, { signal });
  const body: JsonValue = await response.json().catch(() => null);

  if (!response.ok) throw new Error(responseError(body, `Action history request failed with HTTP ${response.status}.`));

  if (!isActionEventPage(body)) throw new Error("Action history response was invalid.");

  return body;
};
