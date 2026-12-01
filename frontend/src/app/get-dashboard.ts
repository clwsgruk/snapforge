import type { Dashboard } from "@monitor/lib/dashboard-types";

const isRecord = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null;

const isDashboard = (value: unknown): value is Dashboard => {
  if (!isRecord(value) || !isRecord(value.summary)) return false;

  const versionedFieldsValid =
    value.snapshot_schema_version === undefined
      ? isRecord(value.monitor) &&
        Array.isArray(value.audit_log) &&
        Array.isArray(value.action_items) &&
        Array.isArray(value.executions)
      : typeof value.snapshot_schema_version === "string" &&
        typeof value.snapshot_generated_at === "string" &&
        typeof value.data_sha === "string" &&
        typeof value.controller_repository === "string" &&
        isRecord(value.schedule) &&
        typeof value.schedule.label === "string" &&
        typeof value.scan_overdue === "boolean" &&
        Array.isArray(value.coverage) &&
        Array.isArray(value.operations) &&
        Array.isArray(value.pending_actions) &&
        typeof value.trusted === "boolean" &&
        typeof value.stale === "boolean" &&
        typeof value.mutations_enabled === "boolean";

  return (
    versionedFieldsValid &&
    typeof value.schema_version === "number" &&
    typeof value.application_version === "string" &&
    typeof value.collected_at === "string" &&
    typeof value.repository_source === "string" &&
    Array.isArray(value.repositories) &&
    Array.isArray(value.failed_runs) &&
    Array.isArray(value.in_progress_runs) &&
    Array.isArray(value.disabled_workflows) &&
    Array.isArray(value.workflow_filename_drift) &&
    Array.isArray(value.pull_requests) &&
    Array.isArray(value.testing_issues) &&
    Array.isArray(value.config_errors) &&
    Array.isArray(value.findings) &&
    Array.isArray(value.classification_history) &&
    isRecord(value.configuration) &&
    typeof value.summary.repository_count === "number" &&
    typeof value.summary.failed_count === "number" &&
    typeof value.summary.in_progress_count === "number" &&
    typeof value.summary.needs_review_count === "number" &&
    typeof value.summary.health === "string"
  );
};

export const getDashboard = async (signal?: AbortSignal): Promise<Dashboard> => {
  const response = await fetch("/api/v1/dashboard", {
    headers: { Accept: "application/json" },
    signal,
  });

  if (!response.ok) {
    const body: unknown = await response.json().catch(() => null);
    const message = isRecord(body) && typeof body.error === "string" ? body.error : undefined;

    throw new Error(message ?? `Dashboard request failed (${response.status})`);
  }

  const body: unknown = await response.json();

  if (!isDashboard(body)) throw new Error("Dashboard response was invalid.");

  return body;
};
