import type { MatchDetail, MatchPage, Overview } from "./analytics-types";

const isRecord = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null;

const isOverview = (value: unknown): value is Overview =>
  isRecord(value) &&
  typeof value.as_of === "number" &&
  typeof value.matches === "number" &&
  typeof value.jobs === "number" &&
  typeof value.repositories === "number" &&
  typeof value.incomplete === "number" &&
  [
    value.days,
    value.classifiers,
    value.repository_facets,
    value.classifier_facets,
    value.policies,
    value.coverage,
  ].every(Array.isArray);

const isMatchPage = (value: unknown): value is MatchPage =>
  isRecord(value) &&
  Array.isArray(value.items) &&
  typeof value.as_of === "number" &&
  typeof value.next_cursor === "number";

const isMatchDetail = (value: unknown): value is MatchDetail =>
  isRecord(value) &&
  typeof value.match_id === "number" &&
  isRecord(value.evaluation) &&
  Array.isArray(value.evaluation.matches) &&
  Array.isArray(value.history);

const read = async <T>(path: string, signal: AbortSignal, valid: (value: unknown) => value is T): Promise<T> => {
  const response = await fetch(path, { signal, headers: { Accept: "application/json" } });
  const body: unknown = await response.json();

  if (!response.ok) {
    const message =
      isRecord(body) && typeof body.error === "string" ? body.error : `Analytics request failed (${response.status}).`;

    throw new Error(message);
  }

  if (!valid(body)) throw new Error("Analytics response was invalid.");

  return body;
};

export const readAnalytics = async (
  query: string,
  signal: AbortSignal,
): Promise<{ overview: Overview; page: MatchPage }> => {
  const params = new URLSearchParams(query);
  const overview = await read(`/api/v1/analytics/classifiers?${params}`, signal, isOverview);

  params.set("as_of", String(overview.as_of));

  const page = await read(`/api/v1/analytics/matches?${params}`, signal, isMatchPage);

  return { overview, page };
};

export const readMatch = (id: string, signal: AbortSignal): Promise<MatchDetail> =>
  read(`/api/v1/analytics/matches/${encodeURIComponent(id)}`, signal, isMatchDetail);

export const githubLink = (raw: string): string | undefined => {
  try {
    const url = new URL(raw);

    if (url.protocol === "https:" && url.hostname === "github.com" && !url.username && !url.password) {
      return url.href;
    }
  } catch {
    return undefined;
  }

  return undefined;
};

export const utcDate = (value: string): string =>
  new Date(value).toLocaleString("en-GB", { timeZone: "UTC", dateStyle: "medium", timeStyle: "short" });
