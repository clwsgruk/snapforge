import type { ExecutionArtifact, ExecutionDetail, ExecutionStep, GitHubRun } from "@monitor/lib/dashboard-types";

const isRecord = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null;
const optionalString = (value: unknown): boolean => value === undefined || typeof value === "string";

const isStep = (value: unknown): value is ExecutionStep =>
  isRecord(value) &&
  Number.isSafeInteger(value.id) &&
  typeof value.name === "string" &&
  [value.child_execution_id, value.started_at, value.completed_at, value.error].every(optionalString);

const isArtifact = (value: unknown): value is ExecutionArtifact =>
  isRecord(value) &&
  typeof value.id === "string" &&
  (value.kind === "patch" || value.kind === "agent-log" || value.kind === "validation-log") &&
  typeof value.label === "string" &&
  typeof value.size === "number" &&
  Number.isFinite(value.size) &&
  value.size >= 0 &&
  typeof value.created_at === "string" &&
  typeof value.url === "string" &&
  [value.repository, value.execution_id, value.summary, value.disposition].every(optionalString);

const optionalArtifacts = (value: unknown): boolean =>
  value === undefined || (Array.isArray(value) && value.every(isArtifact));

const optionalRemediations = (value: unknown): boolean =>
  value === undefined ||
  (Array.isArray(value) &&
    value.every(
      (run) =>
        isRecord(run) &&
        isRecord(run.execution) &&
        typeof run.execution.id === "string" &&
        typeof run.execution.repository === "string" &&
        typeof run.execution.status === "string" &&
        optionalString(run.execution.outcome) &&
        Array.isArray(run.attempts) &&
        run.attempts.every(
          (attempt) =>
            isRecord(attempt) &&
            Number.isSafeInteger(attempt.number) &&
            Number(attempt.number) > 0 &&
            typeof attempt.status === "string" &&
            ["unknown", "agent-running", "validating", "passed", "failed", "cancelled", "no-change"].includes(
              attempt.status,
            ) &&
            [attempt.started_at, attempt.completed_at].every(optionalString) &&
            Array.isArray(attempt.artifacts) &&
            attempt.artifacts.every(isArtifact) &&
            Array.isArray(attempt.validation) &&
            attempt.validation.every(
              (check) =>
                isRecord(check) &&
                typeof check.name === "string" &&
                typeof check.status === "string" &&
                optionalString(check.diagnostic) &&
                Array.isArray(check.logs) &&
                check.logs.every(isArtifact),
            ),
        ),
    ));

const isGitHubRun = (value: unknown): value is GitHubRun =>
  isRecord(value) &&
  [value.id, value.triggering_attempt, value.current_attempt, value.rerun_count].every(Number.isSafeInteger) &&
  [value.name, value.url, value.status, value.conclusion, value.updated_at, value.refreshed_at].every(optionalString) &&
  (value.requested === undefined || typeof value.requested === "boolean") &&
  (value.requested_attempt === undefined || Number.isSafeInteger(value.requested_attempt));

const isExecutionDetail = (value: unknown): value is ExecutionDetail =>
  isRecord(value) &&
  typeof value.id === "string" &&
  typeof value.kind === "string" &&
  typeof value.repository === "string" &&
  typeof value.status === "string" &&
  ["queued", "running", "retrying", "succeeded", "failed", "cancelled", "unknown"].includes(value.status) &&
  Number.isSafeInteger(value.attempts) &&
  typeof value.created_at === "string" &&
  typeof value.updated_at === "string" &&
  [
    value.parent_id,
    value.finding_id,
    value.started_at,
    value.completed_at,
    value.error,
    value.queue,
    value.schedule_name,
    value.outcome,
    value.disposition,
    value.executor_id,
    value.application_version,
  ].every(optionalString) &&
  typeof value.workflow_name === "string" &&
  Array.isArray(value.steps) &&
  value.steps.every(isStep) &&
  optionalArtifacts(value.artifacts) &&
  optionalArtifacts(value.related_artifacts) &&
  optionalRemediations(value.remediations) &&
  (value.github_run === undefined || isGitHubRun(value.github_run));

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
