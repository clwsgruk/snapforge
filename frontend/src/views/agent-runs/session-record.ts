import { isJsonObject, isNumber, isString, type JsonObject, type JsonValue } from "@monitor/lib/json";

import type { AgentRun } from "./agent-run";

export type Session = {
  model: string;
  cost_usd: number | null;
  status: string;
  result: string;
  transcript: string;
  transcript_format?: string;
  validated_for?: "classify" | "remediate";
  answer?: JsonObject;
};

const isSession = (v: JsonValue, kind: AgentRun["kind"]): v is Session =>
  isJsonObject(v) &&
  isString(v.model) &&
  (v.cost_usd === null || (isNumber(v.cost_usd) && Number.isFinite(v.cost_usd) && v.cost_usd >= 0)) &&
  isString(v.status) &&
  isString(v.result) &&
  isString(v.transcript) &&
  (v.transcript_format === undefined || v.transcript_format === "indented-v1") &&
  (v.validated_for === undefined
    ? v.answer === undefined
    : v.validated_for === (kind === "classify" ? "classify" : "remediate") &&
      (v.status === "completed" || (kind === "repair" && v.status === "no-change")) &&
      (v.answer === undefined || (isJsonObject(v.answer) && v.answer.status === v.status)));

export async function readSession(url: string, signal: AbortSignal, kind: AgentRun["kind"]): Promise<Session> {
  const response = await fetch(url, { signal });

  if (!response.ok) throw new Error("Session unavailable");

  const value: JsonValue = await response.json();

  if (!isSession(value, kind)) throw new Error("Invalid session record");

  return value;
}

export const usd = (cost: number): string =>
  new Intl.NumberFormat("en-US", { style: "currency", currency: "USD", maximumSignificantDigits: 8 }).format(cost);
