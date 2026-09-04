import { useState } from "react";

import { AppLink } from "@monitor/app/router";
import type { Execution, ExecutionStep } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { describeExecution, executionOutcomeText } from "@monitor/views/workflows/execution-descriptions";
import "@monitor/views/workflows/repository-scan-group.css";

type RepositoryScanGroupProps = {
  executions: Execution[];
  executionHref: (id: string, expanded: boolean) => string;
  expanded: boolean;
  parentExecutionID: string;
  steps: ExecutionStep[];
};

type ExecutionNode = {
  execution: Execution;
  children: ExecutionNode[];
};

type ScanPipeline = {
  scan: Execution;
  summary: Execution;
  tree: ExecutionNode[];
};

const statusState = (status: Execution["status"]): string => {
  if (status === "failed" || status === "cancelled") return "failed";
  if (status === "succeeded") return "complete";
  return "active";
};

const executionState = (execution: Execution): string =>
  execution.kind === "github-fyi" && execution.outcome === "disabled" ? "neutral" : statusState(execution.status);

const repositoryName = (repository: string): string => repository.split("/").at(-1) ?? repository;

const fallbackRepository = (executionID: string): string => {
  const withoutPrefix = executionID.replace(/^repository-scan:/, "");
  return withoutPrefix.replace(/:\d{8}T\d{6}Z$/, "").replace(/^snapcrafters-/, "");
};

const fallbackStepStatus = (step: ExecutionStep): Execution["status"] => {
  if (step.error) return "failed";
  if (step.completed_at) return "succeeded";
  return "unknown";
};

const withReturnContext = (href: string, returnID: string): string => `${href}&return=${encodeURIComponent(returnID)}`;

const executionLabel = (execution: Execution): string => {
  if (execution.kind === "finding") return "Finding handling";
  if (execution.kind === "remediation") return "Remediation";
  if (execution.kind === "automatic-rerun") return "Rerun";
  if (execution.kind === "github-fyi") return "FYI check";
  return describeExecution(execution.kind).title;
};

const executionTime = (execution: Execution): string =>
  execution.started_at ?? execution.created_at ?? execution.updated_at;

const chronological = (executions: Execution[]): Execution[] =>
  executions.reduce<Execution[]>((ordered, execution) => {
    const index = ordered.findIndex((candidate) => executionTime(candidate) > executionTime(execution));
    if (index < 0) return [...ordered, execution];
    return [...ordered.slice(0, index), execution, ...ordered.slice(index)];
  }, []);

const buildExecutionTree = (rootID: string, executions: Execution[]): ExecutionNode[] => {
  const children = new Map<string, Execution[]>();
  for (const execution of executions) {
    if (!execution.parent_id) continue;
    children.set(execution.parent_id, [...(children.get(execution.parent_id) ?? []), execution]);
  }
  const visit = (parentID: string, visited: Set<string>): ExecutionNode[] =>
    chronological(children.get(parentID) ?? [])
      .filter((execution) => !visited.has(execution.id))
      .map((execution) => {
        visited.add(execution.id);
        return { execution, children: visit(execution.id, visited) };
      });
  return visit(rootID, new Set([rootID]));
};

const flattenTree = (nodes: ExecutionNode[]): Execution[] =>
  nodes.flatMap((node) => [node.execution, ...flattenTree(node.children)]);

const presentableTree = (nodes: ExecutionNode[]): ExecutionNode[] =>
  nodes.flatMap((node) => {
    const children = presentableTree(node.children);
    if (node.execution.kind === "finding" && node.execution.outcome === "notification-checked" && children.length > 0) {
      return children;
    }
    return [{ ...node, children }];
  });

const sentenceCase = (value: string): string => (value ? value[0].toUpperCase() + value.slice(1) : value);

const executionSummary = (execution: Execution): string => {
  const outcome = executionOutcomeText(execution);
  if (execution.kind === "github-fyi") return `FYI ${outcome}`;
  if (execution.outcome) return sentenceCase(outcome);
  return `${executionLabel(execution)} ${outcome}`;
};

const executionReason = (execution: Execution): string =>
  execution.disposition ? sentenceCase(execution.disposition.replaceAll("-", " ")) : executionOutcomeText(execution);

const summaryExecution = (scan: Execution, descendants: Execution[]): Execution => {
  const remediations = descendants.filter((execution) => execution.kind === "remediation");
  const remediation =
    remediations.find((execution) => statusState(execution.status) === "failed") ??
    remediations.find((execution) => statusState(execution.status) === "active") ??
    remediations.at(-1);
  if (remediation) return remediation;
  const activeOrFailed = descendants.find((execution) => statusState(execution.status) !== "complete");
  return activeOrFailed ?? descendants.at(-1) ?? scan;
};

const DownstreamExecutions = ({
  executionHref,
  expanded,
  nodes,
  returnID,
}: {
  executionHref: RepositoryScanGroupProps["executionHref"];
  expanded: boolean;
  nodes: ExecutionNode[];
  returnID: string;
}): React.JSX.Element => (
  <ul className="downstream-execution-list">
    {nodes.map((node) => (
      <li key={node.execution.id}>
        <span aria-hidden="true" className={`scan-status-dot scan-status-dot--${executionState(node.execution)}`} />
        <div>
          <AppLink href={withReturnContext(executionHref(node.execution.id, expanded), returnID)}>
            {executionLabel(node.execution)}
          </AppLink>
          <small>
            {executionReason(node.execution)} · {relativeTime(node.execution.updated_at)}
          </small>
          {node.children.length > 0 && (
            <DownstreamExecutions
              executionHref={executionHref}
              expanded={expanded}
              nodes={node.children}
              returnID={returnID}
            />
          )}
        </div>
      </li>
    ))}
  </ul>
);

const FollowUpRow = ({
  executionHref,
  expanded,
  isOpen,
  parentExecutionID,
  pipeline,
  toggle,
}: {
  executionHref: RepositoryScanGroupProps["executionHref"];
  expanded: boolean;
  isOpen: boolean;
  parentExecutionID: string;
  pipeline: ScanPipeline;
  toggle: () => void;
}): React.JSX.Element => {
  const { scan, summary, tree } = pipeline;
  const downstream = presentableTree(tree);
  const name = repositoryName(scan.repository);
  const label = executionSummary(summary);
  return (
    <li className="repository-scan-row">
      <span
        aria-label={label}
        className={`scan-status-dot scan-status-dot--${executionState(summary)}`}
        role="img"
        title={label}
      />
      <div className="repository-scan-row__content">
        <div className="repository-scan-row__heading">
          <AppLink href={withReturnContext(executionHref(scan.id, expanded), parentExecutionID)}>{name}</AppLink>
          <button
            aria-expanded={isOpen}
            aria-label={`${isOpen ? "Hide" : "Show"} finding flow for ${name}`}
            className="repository-scan-row__toggle"
            onClick={toggle}
            type="button"
          >
            <span aria-hidden="true">›</span>
          </button>
        </div>
        <small>{`${executionSummary(summary)} · ${relativeTime(summary.updated_at)}`}</small>
        {isOpen && downstream.length > 0 && (
          <div className="repository-scan-row__downstream">
            <DownstreamExecutions
              executionHref={executionHref}
              expanded={expanded}
              nodes={downstream}
              returnID={parentExecutionID}
            />
          </div>
        )}
      </div>
    </li>
  );
};

const ScanRow = ({
  executionHref,
  expanded,
  parentExecutionID,
  scan,
}: {
  executionHref: RepositoryScanGroupProps["executionHref"];
  expanded: boolean;
  parentExecutionID: string;
  scan: Execution;
}): React.JSX.Element => {
  const outcome = executionOutcomeText(scan);
  return (
    <li className="repository-scan-row repository-scan-row--routine">
      <span
        aria-label={`Scan ${outcome}`}
        className={`scan-status-dot scan-status-dot--${statusState(scan.status)}`}
        role="img"
      />
      <div className="repository-scan-row__content">
        <AppLink href={withReturnContext(executionHref(scan.id, expanded), parentExecutionID)}>
          {repositoryName(scan.repository)}
        </AppLink>
        <small>
          {sentenceCase(outcome)} · {relativeTime(scan.updated_at)}
        </small>
      </div>
    </li>
  );
};

const scanSummary = (scans: ScanPipeline[]): string => {
  const completed = scans.filter(({ scan }) => scan.status === "succeeded").length;
  const failed = scans.filter(({ scan }) => scan.status === "failed" || scan.status === "cancelled").length;
  const active = scans.length - completed - failed;
  return [
    completed > 0 ? `${completed} completed` : "",
    failed > 0 ? `${failed} failed` : "",
    active > 0 ? `${active} in progress` : "",
  ]
    .filter(Boolean)
    .join(" · ");
};

export const RepositoryScanGroup = ({
  executions,
  executionHref,
  expanded,
  parentExecutionID,
  steps,
}: RepositoryScanGroupProps): React.JSX.Element => {
  const [openScans, setOpenScans] = useState<Set<string>>(() => new Set());
  const scans: ScanPipeline[] = steps.map((step) => {
    const childID = step.child_execution_id ?? "";
    const child = executions.find((execution) => execution.id === childID);
    const scan: Execution =
      child ??
      ({
        id: childID,
        kind: "repository-scan",
        repository: fallbackRepository(childID),
        status: fallbackStepStatus(step),
        attempts: 0,
        created_at: step.started_at ?? "",
        updated_at: step.completed_at ?? step.started_at ?? "",
      } satisfies Execution);
    const tree = buildExecutionTree(childID, executions);
    const descendants = flattenTree(tree);
    return { scan, tree, summary: summaryExecution(scan, descendants) };
  });
  const followUps = scans.filter(({ tree }) => tree.length > 0);
  const exceptionalScans = scans.filter(({ scan }) => scan.status !== "succeeded");
  const routine = scans.filter(({ scan, tree }) => scan.status === "succeeded" && tree.length === 0);
  let scanGroupState = "active";
  if (scans.some(({ scan }) => statusState(scan.status) === "failed")) scanGroupState = "failed";
  else if (scans.every(({ scan }) => statusState(scan.status) === "complete")) scanGroupState = "complete";
  let followUpState = "active";
  if (followUps.some(({ summary }) => statusState(summary.status) === "failed")) followUpState = "failed";
  else if (followUps.every(({ summary }) => statusState(summary.status) === "complete")) followUpState = "complete";
  const followUpCount = followUps.reduce((count, { tree }) => count + tree.length, 0);

  const toggleScan = (scanID: string): void => {
    setOpenScans((current) => {
      const next = new Set(current);
      if (next.has(scanID)) next.delete(scanID);
      else next.add(scanID);
      return next;
    });
  };

  return (
    <>
      <li className={`step-list__${scanGroupState} step-list__scan-group`}>
        <span className="step-marker" aria-hidden="true" />
        <div className="repository-scan-group">
          <strong>Repository scans</strong>
          <small>{scanSummary(scans)}</small>
          {exceptionalScans.length > 0 && (
            <ul className="repository-scan-list repository-scan-list--exceptions">
              {exceptionalScans.map(({ scan }) => (
                <ScanRow
                  executionHref={executionHref}
                  expanded={expanded}
                  key={scan.id}
                  parentExecutionID={parentExecutionID}
                  scan={scan}
                />
              ))}
            </ul>
          )}
          {routine.length > 0 && (
            <details className="routine-scans">
              <summary>
                <strong>Routine scans</strong>
                <small>{routine.length} completed without findings</small>
              </summary>
              <ul className="repository-scan-list repository-scan-list--routine">
                {routine.map(({ scan }) => (
                  <ScanRow
                    executionHref={executionHref}
                    expanded={expanded}
                    key={scan.id}
                    parentExecutionID={parentExecutionID}
                    scan={scan}
                  />
                ))}
              </ul>
            </details>
          )}
        </div>
      </li>
      {followUps.length > 0 && (
        <li className={`step-list__${followUpState} step-list__follow-up-group`}>
          <span className="step-marker" aria-hidden="true" />
          <div className="repository-scan-group">
            <strong>Follow-up activity</strong>
            <small>
              {followUpCount} {followUpCount === 1 ? "flow" : "flows"} across {followUps.length}{" "}
              {followUps.length === 1 ? "repository" : "repositories"}
            </small>
            <ul className="repository-scan-list repository-scan-list--activity">
              {followUps.map((pipeline) => (
                <FollowUpRow
                  executionHref={executionHref}
                  expanded={expanded}
                  isOpen={openScans.has(pipeline.scan.id)}
                  key={pipeline.scan.id}
                  parentExecutionID={parentExecutionID}
                  pipeline={pipeline}
                  toggle={() => toggleScan(pipeline.scan.id)}
                />
              ))}
            </ul>
          </div>
        </li>
      )}
    </>
  );
};
