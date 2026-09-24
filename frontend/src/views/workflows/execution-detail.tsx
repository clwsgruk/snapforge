import { Button } from "@canonical/react-ds-global";
import { useEffect, useRef, useState } from "react";

import { AppLink } from "@monitor/app/router";
import { DetailPanelHeader, DetailPanelClose } from "@monitor/components/detail-panel";
import { StatusIndicator } from "@monitor/components/status-indicator";
import type {
  ActionItem,
  ClassificationRevision,
  Execution,
  ExecutionArtifact,
  ExecutionDetail,
  ExecutionStep,
  Finding,
} from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { repositoryName } from "@monitor/lib/repository";
import { AgentSummaries } from "@monitor/views/workflows/agent-summaries";
import { ArtifactReadiness } from "@monitor/views/workflows/artifact-readiness";
import { ArtifactResult } from "@monitor/views/workflows/artifact-result";
import {
  describeExecution,
  describeExecutionScope,
  describeStep,
  executionOutcomeText,
} from "@monitor/views/workflows/execution-descriptions";
import { conciseExecutionError } from "@monitor/views/workflows/execution-error";
import { GitHubRerunSummary } from "@monitor/views/workflows/github-rerun-summary";
import { JSONResult } from "@monitor/views/workflows/json-result";
import { withReturnContext } from "@monitor/views/workflows/lib/execution-navigation";
import { descendantExecutions } from "@monitor/views/workflows/lib/execution-tree";
import { RemediationOutput } from "@monitor/views/workflows/remediation-output";
import { RepositoryCaseSummary } from "@monitor/views/workflows/repository-case-summary";
import { RepositoryScanGroup } from "@monitor/views/workflows/repository-scan-group";
import { WorkflowFacts } from "@monitor/views/workflows/workflow-facts";
import { WorkflowNotice } from "@monitor/views/workflows/workflow-notice";
import "@monitor/views/workflows/execution-detail.css";

type ExecutionDetailViewProps = {
  busy: boolean;
  actions: ActionItem[];
  classifications: ClassificationRevision[];
  detail: ExecutionDetail | null;
  error: { id: string; message: string } | null;
  executions: Execution[];
  expanded: boolean;
  onCancel: () => void;
  onClose: () => void;
  onRerun: () => void;
  onRetryRemediation: (guidance: string) => void;
  returnID: string | null;
  selectedID: string;
  executionHref: (id: string, expanded: boolean) => string;
  indexLabel?: string;
  findings: Finding[];
};

const criticality = (status: Execution["status"]): "success" | "error" | "warning" | "information" => {
  if (status === "failed") return "error";

  if (status === "succeeded") return "success";

  if (status === "retrying") return "warning";

  return "information";
};

const executionCriticality = (execution: Execution): "success" | "error" | "warning" | "information" =>
  ["validation-failed", "revision-limit-reached"].includes(execution.outcome ?? "")
    ? "error"
    : executionStatusCriticality(execution);

const executionStatusCriticality = (execution: Execution): "success" | "error" | "warning" | "information" =>
  execution.kind === "github-fyi" && execution.outcome === "disabled" ? "information" : criticality(execution.status);

const isInFlight = (status: Execution["status"]): boolean => ["queued", "running", "retrying"].includes(status);

const fileSize = (bytes: number): string => {
  if (bytes < 1024) return `${bytes} B`;

  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`;

  return `${(bytes / (1024 * 1024)).toFixed(1)} MiB`;
};

const stepOutputURL = (executionID: string, stepID: number): string =>
  `/api/v1/executions/${encodeURIComponent(executionID)}/steps/${stepID}/output`;

const executionStepState = (stepError: string | undefined, completedAt: string | undefined): string => {
  if (stepError) return "failed";

  if (completedAt) return "complete";

  return "active";
};

const executionStatusState = (status: Execution["status"]): string => {
  if (status === "failed" || status === "cancelled") return "failed";

  if (status === "succeeded") return "complete";

  return "active";
};

const humanizeValue = (value: string): string => {
  const words = value.replaceAll(/[._-]+/g, " ");

  return words.length === 0 ? value : words[0].toUpperCase() + words.slice(1);
};

const childStepTiming = (execution: Execution): string => {
  if (execution.status === "succeeded") return `Completed ${relativeTime(execution.updated_at)}`;

  if (execution.status === "failed") return `Failed ${relativeTime(execution.updated_at)}`;

  if (execution.status === "cancelled") return `Cancelled ${relativeTime(execution.updated_at)}`;

  if (execution.status === "retrying") return `Retrying · updated ${relativeTime(execution.updated_at)}`;

  if (execution.status === "queued") return "Queued";

  return `In progress · updated ${relativeTime(execution.updated_at)}`;
};

const executionStepTiming = (step: ExecutionStep, child: Execution | undefined): string => {
  if (child) return childStepTiming(child);

  if (step.completed_at) return `Completed ${relativeTime(step.completed_at)}`;

  return "In progress";
};

const executionNavigationTitle = (execution: Execution | undefined): string => {
  if (!execution) return "parent run";

  if (execution.kind === "repository-scan") return repositoryName(execution.repository) || "repository scan";

  return describeExecution(execution.kind).title.replace(/^Run /, "").toLowerCase();
};

const groupArtifactsByRepository = (artifacts: ExecutionArtifact[]): Array<[string, ExecutionArtifact[]]> =>
  Object.entries(
    artifacts.reduce<Record<string, ExecutionArtifact[]>>((groups, artifact) => {
      const repository = artifact.repository ?? "Other output";

      return { ...groups, [repository]: [...(groups[repository] ?? []), artifact] };
    }, {}),
  );

const RemediationRetryForm = ({
  busy,
  detail,
  findings,
  onRetry,
}: {
  busy: boolean;
  detail: ExecutionDetail;
  findings: Finding[];
  onRetry: (guidance: string) => void;
}): React.JSX.Element | null => {
  const [guidance, setGuidance] = useState("");

  const validationFailed = detail.status === "succeeded" && detail.outcome === "validation-failed";

  const runnerRetryFailed =
    detail.status === "failed" &&
    Boolean(detail.retry_of) &&
    detail.error?.includes("maintenance runner request failed") === true;

  if (
    detail.kind !== "remediation" ||
    (!validationFailed && !runnerRetryFailed) ||
    !findings.some((finding) => finding.id === detail.finding_id && finding.status === "open")
  )
    return null;

  return (
    <form
      className="remediation-retry-form"
      onSubmit={(event) => {
        event.preventDefault();
        onRetry(guidance);
      }}
    >
      <label htmlFor="remediation-retry-guidance">Guidance for the next repair attempt (optional)</label>
      <textarea
        id="remediation-retry-guidance"
        maxLength={4000}
        onChange={(event) => setGuidance(event.target.value)}
        rows={3}
        value={guidance}
      />
      <small>
        The agent receives the last patch and failed validation log. A new run will validate its patch before any
        proposal.
      </small>
      <Button importance="primary" anticipation="constructive" loading={busy} type="submit">
        Retry remediation
      </Button>
    </form>
  );
};

export const ExecutionDetailView = ({
  actions,
  busy,
  classifications,
  detail,
  error,
  executions,
  expanded,
  onCancel,
  onClose,
  onRerun,
  onRetryRemediation,
  returnID,
  selectedID,
  executionHref,
  indexLabel = "run history",
  findings,
}: ExecutionDetailViewProps): React.JSX.Element => {
  const heading = useRef<HTMLHeadingElement>(null);

  useEffect(() => {
    const opener = document.activeElement;

    return (): void => {
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus({ preventScroll: true });
    };
  }, []);
  useEffect(() => {
    if (selectedID && (expanded || heading.current?.closest('[role="dialog"]'))) {
      heading.current?.focus({ preventScroll: true });
    }
  }, [expanded, selectedID]);

  const repositoryScanSteps = detail?.steps.filter((step) => step.name === "maintenance.repository-scan") ?? [];
  const firstRepositoryScanID = repositoryScanSteps[0]?.id;
  const navigationParentID = detail?.id === selectedID ? (detail.parent_id ?? returnID) : returnID;

  const navigationParent = navigationParentID
    ? executions.find((execution) => execution.id === navigationParentID)
    : undefined;

  const childExecutions =
    detail?.id === selectedID
      ? executions
          .filter(
            (execution) =>
              execution.parent_id === detail.id &&
              !(detail.kind === "maintenance.scheduled-discovery" && execution.kind === "repository-scan"),
          )
          .reduce<Execution[]>((ordered, execution) => {
            const index = ordered.findIndex((candidate) => candidate.created_at > execution.created_at);

            if (index < 0) return [...ordered, execution];

            return [...ordered.slice(0, index), execution, ...ordered.slice(index)];
          }, [])
      : [];

  const remediations = detail?.id === selectedID ? (detail.remediations ?? []) : [];

  const groupedArtifacts = new Set(
    remediations.flatMap((run) =>
      run.attempts.flatMap((attempt) => attempt.artifacts.map((artifact) => `${run.execution.id}:${artifact.id}`)),
    ),
  );

  const groupedIDs = new Set(
    remediations.flatMap((run) => run.attempts.flatMap((attempt) => attempt.artifacts.map((artifact) => artifact.id))),
  );

  const directArtifacts =
    detail?.id === selectedID ? (detail.artifacts ?? []).filter((artifact) => !groupedIDs.has(artifact.id)) : [];

  const relatedArtifactGroups =
    detail?.id === selectedID
      ? groupArtifactsByRepository(
          (detail.related_artifacts ?? []).filter(
            (artifact) => !groupedArtifacts.has(`${artifact.execution_id}:${artifact.id}`),
          ),
        )
      : [];

  const expandHref = returnID
    ? withReturnContext(executionHref(selectedID, true), returnID)
    : executionHref(selectedID, true);

  const collapseHref = returnID
    ? withReturnContext(executionHref(selectedID, false), returnID)
    : executionHref(selectedID, false);

  const needsDecision = actions.some((action) => action.state === "pending" && action.execution_id === detail?.id);
  const reportDescendants = detail?.kind === "repository-scan" ? descendantExecutions(detail.id, executions) : [];
  const reportFindingIDs = new Set(reportDescendants.flatMap((execution) => execution.finding_id ?? []));

  const repositoryReport =
    detail?.kind === "repository-scan"
      ? {
          repository: detail.repository,
          inspection: detail,
          follow_up_executions: reportDescendants,
          findings: findings.filter((finding) => reportFindingIDs.has(finding.id)),
          classifications: classifications.filter((classification) => reportFindingIDs.has(classification.finding_id)),
          decisions: actions.filter(
            (action) =>
              (action.finding_id && reportFindingIDs.has(action.finding_id)) ||
              reportDescendants.some((execution) => execution.id === action.execution_id),
          ),
        }
      : null;

  return (
    <div className={`workflow-detail-layer${expanded ? " workflow-detail-layer--expanded" : ""}`}>
      <section
        aria-labelledby="workflow-detail-title"
        className={`detail-panel workflow-detail${expanded ? " workflow-detail--expanded" : ""}`}
        role={expanded ? "region" : "dialog"}
      >
        <DetailPanelHeader className="workflow-detail__header">
          <div>
            {navigationParentID && (
              <AppLink className="detail-back-link" href={executionHref(navigationParentID, expanded)}>
                Back to {executionNavigationTitle(navigationParent)}
              </AppLink>
            )}
            <span className="eyebrow">
              {detail?.id === selectedID ? describeExecutionScope(detail.kind, detail.repository) : "Snapforge run"}
            </span>
            <h3 id="workflow-detail-title" ref={heading} tabIndex={-1}>
              {detail?.id === selectedID ? describeExecution(detail.kind).title : "Execution details"}
            </h3>
          </div>
          <div className="workflow-detail__actions">
            {expanded ? (
              <>
                <AppLink className="detail-mode-link" href={collapseHref}>
                  Collapse to fly-out
                </AppLink>
                <DetailPanelClose label={`Back to ${indexLabel}`} onClick={onClose}>
                  Back to {indexLabel}
                </DetailPanelClose>
              </>
            ) : (
              <>
                <AppLink className="detail-mode-link" href={expandHref}>
                  Expand run
                </AppLink>
                <DetailPanelClose label="Close execution details" onClick={onClose} />
              </>
            )}
          </div>
        </DetailPanelHeader>
        <div className="detail-panel__body workflow-detail__body">
          {error?.id === selectedID && (
            <div className="notification negative" role="alert">
              {error.message}
            </div>
          )}
          {detail?.id !== selectedID && error?.id !== selectedID && (
            <div className="loading-state">
              <span className="loading-indicator" /> Loading execution
            </div>
          )}
          {detail?.id === selectedID && (
            <>
              {detail.kind !== "repository-scan" && (
                <StatusIndicator
                  tone={needsDecision ? "warning" : executionCriticality(detail)}
                  label={needsDecision ? "Needs decision" : executionOutcomeText(detail)}
                />
              )}
              {detail.kind === "repository-scan" && (
                <RepositoryCaseSummary
                  actions={actions}
                  classifications={classifications}
                  detail={detail}
                  executions={executions}
                  findings={findings}
                />
              )}
              {detail.kind === "automatic-rerun" && detail.github_run && <GitHubRerunSummary run={detail.github_run} />}
              {detail.retry_of && (
                <p className="remediation-retry-origin">
                  Continued from <AppLink href={executionHref(detail.retry_of, expanded)}>previous remediation</AppLink>
                  .
                </p>
              )}
              {(remediations.length > 0 || directArtifacts.length > 0 || relatedArtifactGroups.length > 0) && (
                <section className="run-artifacts" aria-labelledby="run-artifacts-heading">
                  <h4 id="run-artifacts-heading">Run output</h4>
                  {remediations.map((run) => (
                    <div className="run-artifact-group" key={run.execution.id}>
                      {run.execution.id !== detail.id && (
                        <AppLink href={executionHref(run.execution.id, expanded)}>
                          {repositoryName(run.execution.repository)} · Remediation{" "}
                          {relativeTime(run.execution.started_at || run.execution.created_at)}
                        </AppLink>
                      )}
                      <RemediationOutput run={run} expanded={expanded} actions={actions} />
                    </div>
                  ))}
                  {directArtifacts.length > 0 && (
                    <>
                      <ArtifactReadiness actions={actions} artifacts={directArtifacts} execution={detail} />
                      <AgentSummaries artifacts={directArtifacts} status={detail.status} />
                      <ul>
                        {directArtifacts.map((artifact) => (
                          <li key={artifact.id}>
                            <ArtifactResult artifact={artifact} size={fileSize(artifact.size)} workspace={expanded} />
                          </li>
                        ))}
                      </ul>
                    </>
                  )}
                  {relatedArtifactGroups.map(([repository, artifacts]) => {
                    const artifactExecution = executions.find((execution) =>
                      artifacts.some((artifact) => artifact.execution_id === execution.id),
                    );

                    return (
                      <div className="run-artifact-group" key={repository}>
                        <strong>{repositoryName(repository)}</strong>
                        <ArtifactReadiness actions={actions} artifacts={artifacts} execution={artifactExecution} />
                        <AgentSummaries artifacts={artifacts} status={artifactExecution?.status} />
                        <ul>
                          {artifacts.map((artifact) => (
                            <li key={artifact.id}>
                              <ArtifactResult artifact={artifact} size={fileSize(artifact.size)} workspace={expanded} />
                            </li>
                          ))}
                        </ul>
                      </div>
                    );
                  })}
                </section>
              )}
              <details
                className={`technical-execution${detail.kind === "repository-scan" ? "" : " technical-execution--primary"}`}
                open={detail.kind === "repository-scan" ? undefined : true}
              >
                <summary>Technical execution</summary>
                <div className="technical-execution__content">
                  <WorkflowFacts className="detail-metadata">
                    <div>
                      <dt>Workflow</dt>
                      <dd title={detail.workflow_name}>{describeExecution(detail.kind).title}</dd>
                    </div>
                    <div>
                      <dt>Execution attempts</dt>
                      <dd>{detail.attempts}</dd>
                    </div>
                    <div>
                      <dt>Started</dt>
                      <dd>{relativeTime(detail.started_at)}</dd>
                    </div>
                    <div>
                      <dt>Updated</dt>
                      <dd>{relativeTime(detail.updated_at)}</dd>
                    </div>
                    {detail.queue && (
                      <div>
                        <dt>Queue</dt>
                        <dd title={detail.queue}>{humanizeValue(detail.queue)}</dd>
                      </div>
                    )}
                    {detail.parent_id && (
                      <div>
                        <dt>Parent</dt>
                        <dd>
                          <AppLink className="inline-link" href={executionHref(detail.parent_id, expanded)}>
                            {navigationParent ? describeExecution(navigationParent.kind).title : "Parent run"}
                          </AppLink>
                        </dd>
                      </div>
                    )}
                  </WorkflowFacts>
                  {childExecutions.length > 0 && (
                    <section className="child-runs" aria-labelledby="child-runs-heading">
                      <h4 id="child-runs-heading">Child runs</h4>
                      <ul>
                        {childExecutions.map((execution) => (
                          <li key={execution.id}>
                            <span
                              aria-hidden="true"
                              className={`scan-status-dot scan-status-dot--${
                                execution.kind === "github-fyi" && execution.outcome === "disabled"
                                  ? "neutral"
                                  : executionStatusState(execution.status)
                              }`}
                            />
                            <div>
                              <strong>{describeExecution(execution.kind).title}</strong>
                              <small>
                                {executionOutcomeText(execution)} · {relativeTime(execution.updated_at)}
                              </small>
                            </div>
                          </li>
                        ))}
                      </ul>
                    </section>
                  )}
                  {detail.error && (
                    <WorkflowNotice className="execution-error" tone="error">
                      <strong>What happened</strong>
                      <p>{conciseExecutionError(detail.error)}</p>
                      <details>
                        <summary>Technical details</summary>
                        <pre>{detail.error}</pre>
                      </details>
                    </WorkflowNotice>
                  )}
                  {isInFlight(detail.status) && (
                    <Button importance="secondary" anticipation="caution" loading={busy} onClick={onCancel}>
                      Cancel run and children
                    </Button>
                  )}
                  {detail.kind === "automatic-rerun" && detail.status === "failed" && (
                    <Button importance="primary" anticipation="constructive" loading={busy} onClick={onRerun}>
                      Re-run GitHub workflow
                    </Button>
                  )}
                  <RemediationRetryForm busy={busy} detail={detail} findings={findings} onRetry={onRetryRemediation} />
                  <h4>Steps</h4>
                  <ol className="step-list">
                    {detail.steps.map((step) => {
                      if (step.name.startsWith("DBOS.")) return null;

                      if (step.name === "maintenance.repository-scan" && step.child_execution_id) {
                        if (step.id !== firstRepositoryScanID) return null;

                        return (
                          <RepositoryScanGroup
                            executions={executions}
                            executionHref={executionHref}
                            expanded={expanded}
                            key={step.id}
                            parentExecutionID={detail.id}
                            steps={repositoryScanSteps}
                          />
                        );
                      }

                      const presentation = describeStep(step.name);

                      const childExecution = step.child_execution_id
                        ? executions.find((execution) => execution.id === step.child_execution_id)
                        : undefined;

                      const stepState = childExecution
                        ? executionStatusState(childExecution.status)
                        : executionStepState(step.error, step.completed_at);

                      const compactSetup =
                        detail.kind === "maintenance.scheduled-discovery" &&
                        (step.name === "collect-expired-artifacts" || step.name === "discover-tokenator-repositories");

                      const timing = executionStepTiming(step, childExecution);
                      const showResult = step.output !== undefined && step.name !== "discover-tokenator-repositories";

                      return (
                        <li
                          className={`step-list__${stepState}${compactSetup ? " step-list__compact-setup" : ""}`}
                          key={step.id}
                        >
                          <span className="step-marker" aria-hidden="true" />
                          <div>
                            <strong>{presentation.title}</strong>
                            {!compactSetup && <p>{presentation.description}</p>}
                            <small>{timing}</small>
                            {step.error && (
                              <div className="step-error">
                                <p>{conciseExecutionError(step.error)}</p>
                                <details>
                                  <summary>Technical details</summary>
                                  <pre>{step.error}</pre>
                                </details>
                              </div>
                            )}
                            {showResult && (
                              <details className={`step-result${compactSetup ? " step-result--compact" : ""}`}>
                                <summary>{compactSetup ? "View result" : "JSON result"}</summary>
                                <div className="step-result__actions">
                                  <a
                                    className="app-link"
                                    href={stepOutputURL(detail.id, step.id)}
                                    target="_blank"
                                    rel="noreferrer"
                                  >
                                    Open in new tab
                                  </a>
                                  <a
                                    className="app-link"
                                    href={`${stepOutputURL(detail.id, step.id)}?download=1`}
                                    download={`step-${step.id}-result.json`}
                                  >
                                    Download JSON
                                  </a>
                                </div>
                                <JSONResult value={step.output} />
                              </details>
                            )}
                          </div>
                        </li>
                      );
                    })}
                  </ol>
                </div>
              </details>
              {repositoryReport && (
                <details className="execution-report">
                  <summary>Consolidated JSON report</summary>
                  <p>Inspection data and all follow-up outcomes for this repository in one place.</p>
                  <JSONResult value={repositoryReport} />
                </details>
              )}
            </>
          )}
        </div>
      </section>
    </div>
  );
};
