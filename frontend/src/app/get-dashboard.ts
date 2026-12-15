import { withRevision } from "@monitor/app/revision-url";
import { isActionEvent } from "@monitor/lib/action-event";
import type { Dashboard } from "@monitor/lib/dashboard-types";
import {
  isBoolean,
  isJsonObject,
  isNumber,
  isString,
  responseError,
  type JsonObject,
  type JsonValue,
} from "@monitor/lib/json";

// Check the shape consumed by the UI. The publisher owns domain validation.
const rows = (value: JsonValue | undefined, valid: (row: JsonObject) => boolean): boolean =>
  Array.isArray(value) && value.every((row) => isJsonObject(row) && valid(row));

const strings = (row: JsonObject, ...fields: string[]): boolean => fields.every((key) => isString(row[key]));
const optionalString = (value: JsonValue | undefined): boolean => value === undefined || isString(value);

const isRun = (run: JsonValue | undefined): boolean =>
  isJsonObject(run) && strings(run, "repository", "workflow") && isNumber(run.run_id) && isNumber(run.run_attempt);

const isArtifact = (file: JsonObject): boolean =>
  strings(file, "name", "digest", "expires_at") &&
  optionalString(file.kind) &&
  isBoolean(file.redacted) &&
  isNumber(file.run_id) &&
  isNumber(file.run_attempt);

const isReceipt = (row: JsonObject): boolean =>
  strings(row, "effect", "repository", "recorded_at") &&
  optionalString(row.url) &&
  (row.number === undefined || isNumber(row.number));

const isAttempt = (row: JsonObject): boolean =>
  isString(row.status) &&
  isNumber(row.iteration) &&
  (row.validations === undefined || rows(row.validations, (check) => strings(check, "name", "status"))) &&
  (row.evidence === undefined || rows(row.evidence, isArtifact));

const isOperation = (row: JsonObject): boolean =>
  strings(row, "id", "kind", "status", "label", "created_at", "updated_at") &&
  row.id !== "" &&
  isBoolean(row.operator_retry_allowed) &&
  optionalString(row.outcome) &&
  optionalString(row.reason) &&
  (row.subject === undefined || (isJsonObject(row.subject) && optionalString(row.subject.repository))) &&
  (row.intent === undefined || (isJsonObject(row.intent) && strings(row.intent, "action", "subject_id"))) &&
  (row.owner === undefined || (isJsonObject(row.owner) && isRun(row.owner.run))) &&
  rows(row.phases, (phase) => strings(phase, "name", "job", "status") && isRun(phase.run)) &&
  (row.attempts === undefined || rows(row.attempts, isAttempt)) &&
  (row.receipts === undefined || rows(row.receipts, isReceipt)) &&
  (row.evidence === undefined || rows(row.evidence, isArtifact)) &&
  (row.public_evidence === undefined ||
    rows(
      row.public_evidence,
      (file) =>
        strings(file, "event_id", "member") && isJsonObject(file.ref) && strings(file.ref, "kind", "name", "digest"),
    )) &&
  (row.audit_events === undefined || rows(row.audit_events, isActionEvent));

const isDecision = (row: JsonObject): boolean =>
  strings(row, "id", "kind", "state", "repository", "binding_hash", "title", "summary", "created_at") &&
  row.id !== "" &&
  optionalString(row.request_id) &&
  (row.review === undefined ||
    (isJsonObject(row.review) && strings(row.review, "base_sha", "staging_repository", "staging_commit_sha")));

const isControl = (row: JsonObject): boolean =>
  isString(row.action) &&
  row.action !== "" &&
  isBoolean(row.enabled) &&
  optionalString(row.subject_id) &&
  optionalString(row.binding_hash);

const isAssessment = (row: JsonObject): boolean =>
  strings(row, "id", "finding_id", "repository", "classifier_id", "disposition", "summary", "created_at") &&
  isNumber(row.revision) &&
  isBoolean(row.authoritative) &&
  optionalString(row.source_url);

const isWorkflowRun = (row: JsonObject): boolean => strings(row, "repo", "name", "role") && isNumber(row.id);
const isWorkflow = (row: JsonObject): boolean => strings(row, "repo", "name", "path", "state");
const isIssue = (row: JsonObject): boolean => strings(row, "repo", "title", "url") && isNumber(row.number);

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
    rows(value.coverage, (row) => isString(row.repository) && isBoolean(row.stale)) &&
    rows(value.operations, isOperation) &&
    rows(value.pending_actions, isDecision) &&
    optionalString(value.csrf_token) &&
    (value.latest_measurement === undefined ||
      (isJsonObject(value.latest_measurement) && isJsonObject(value.latest_measurement.measure))) &&
    isBoolean(value.trusted) &&
    isBoolean(value.stale) &&
    isBoolean(value.mutations_enabled) &&
    isBoolean(value.writes_enabled) &&
    rows(value.allowed_controls, isControl) &&
    isNumber(value.schema_version) &&
    isString(value.application_version) &&
    isString(value.collected_at) &&
    isString(value.repository_source) &&
    Array.isArray(value.repositories) &&
    value.repositories.every(isString) &&
    rows(value.failed_runs, isWorkflowRun) &&
    rows(value.in_progress_runs, isWorkflowRun) &&
    isJsonObject(value.comment_recorded_at) &&
    rows(value.requested_reruns, (row) => isWorkflowRun(row) && isString(row.rerun_requested_at)) &&
    rows(value.disabled_workflows, isWorkflow) &&
    rows(value.workflow_filename_drift, isWorkflow) &&
    rows(value.pull_requests, isIssue) &&
    rows(value.testing_issues, isIssue) &&
    rows(value.config_errors, (row) => isString(row.message)) &&
    rows(value.findings, (row) => strings(row, "id", "repository", "kind", "status", "summary", "last_seen_at")) &&
    rows(value.classification_history, isAssessment) &&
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
