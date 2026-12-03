import { withRevision } from "@monitor/app/revision-url";
import type { Dashboard } from "@monitor/lib/dashboard-types";
import { isBoolean, isJsonObject, isNumber, isString, responseError, type JsonValue } from "@monitor/lib/json";

const isDashboard = (value: JsonValue): value is Dashboard => {
  if (!isJsonObject(value) || !isJsonObject(value.summary)) return false;

  return (
    value.snapshot_schema_version === "snapforge-dashboard-v2" &&
    isString(value.snapshot_generated_at) &&
    isString(value.data_sha) &&
    isString(value.controller_repository) &&
    isJsonObject(value.schedule) &&
    isString(value.schedule.label) &&
    isBoolean(value.scan_overdue) &&
    Array.isArray(value.coverage) &&
    Array.isArray(value.operations) &&
    Array.isArray(value.pending_actions) &&
    isBoolean(value.trusted) &&
    isBoolean(value.stale) &&
    isBoolean(value.mutations_enabled) &&
    isBoolean(value.writes_enabled) &&
    Array.isArray(value.allowed_controls) &&
    isNumber(value.schema_version) &&
    isString(value.application_version) &&
    isString(value.collected_at) &&
    isString(value.repository_source) &&
    Array.isArray(value.repositories) &&
    Array.isArray(value.failed_runs) &&
    Array.isArray(value.in_progress_runs) &&
    isJsonObject(value.comment_recorded_at) &&
    Array.isArray(value.requested_reruns) &&
    Array.isArray(value.disabled_workflows) &&
    Array.isArray(value.workflow_filename_drift) &&
    Array.isArray(value.pull_requests) &&
    Array.isArray(value.testing_issues) &&
    Array.isArray(value.config_errors) &&
    Array.isArray(value.findings) &&
    Array.isArray(value.classification_history) &&
    isNumber(value.summary.repository_count) &&
    isNumber(value.summary.failed_count) &&
    isNumber(value.summary.in_progress_count) &&
    isNumber(value.summary.needs_review_count) &&
    isString(value.summary.health)
  );
};

export const getDashboard = async (signal?: AbortSignal, revision: string | null = null): Promise<Dashboard> => {
  const response = await fetch(withRevision("/api/v1/dashboard", revision), {
    headers: { Accept: "application/json" },
    signal,
  });

  if (!response.ok) {
    const body: JsonValue = await response.json().catch(() => null);

    throw new Error(responseError(body, `Dashboard request failed (${response.status})`));
  }

  const body: JsonValue = await response.json();

  if (!isDashboard(body)) throw new Error("Dashboard response was invalid.");

  return body;
};
