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
  if (execution.kind === "finding") return "Classification";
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

const ScanRow = ({
  executionHref,
  expanded,
  isOpen,
  parentExecutionID,
  pipeline,
  routine = false,
  toggle,
}: {
  executionHref: RepositoryScanGroupProps["executionHref"];
  expanded: boolean;
  isOpen: boolean;
  parentExecutionID: string;
  pipeline: ScanPipeline;
  routine?: boolean;
  toggle?: () => void;
}): React.JSX.Element => {
  const { scan, summary, tree } = pipeline;
  const downstream = presentableTree(tree);
  const name = repositoryName(scan.repository);
  const label = routine ? "Scan succeeded" : executionSummary(summary);
  return (
    <li className={`repository-scan-row${routine ? " repository-scan-row--routine" : ""}`}>
      <span
        aria-label={label}
        className={`scan-status-dot scan-status-dot--${routine ? statusState(scan.status) : executionState(summary)}`}
        role="img"
        title={label}
      />
      <div className="repository-scan-row__content">
        <div className="repository-scan-row__heading">
          <AppLink href={withReturnContext(executionHref(scan.id, expanded), parentExecutionID)}>{name}</AppLink>
          {!routine && tree.length > 0 && (
            <button
              aria-expanded={isOpen}
              aria-label={`${isOpen ? "Hide" : "Show"} downstream work for ${name}`}
              className="repository-scan-row__toggle"
              onClick={toggle}
              type="button"
            >
              <span aria-hidden="true">›</span>
            </button>
          )}
        </div>
        <small>
          {routine
            ? relativeTime(scan.updated_at)
            : `${executionSummary(summary)} · ${relativeTime(summary.updated_at)}`}
        </small>
        {!routine && isOpen && downstream.length > 0 && (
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
  const activity = scans.filter(({ scan, tree }) => scan.status !== "succeeded" || tree.length > 0);
  const routine = scans.filter(({ scan, tree }) => scan.status === "succeeded" && tree.length === 0);
  let groupState = "active";
  if (scans.some(({ summary }) => statusState(summary.status) === "failed")) groupState = "failed";
  else if (scans.every(({ summary }) => statusState(summary.status) === "complete")) groupState = "complete";

  const toggleScan = (scanID: string): void => {
    setOpenScans((current) => {
      const next = new Set(current);
      if (next.has(scanID)) next.delete(scanID);
      else next.add(scanID);
      return next;
    });
  };

  return (
    <li className={`step-list__${groupState} step-list__scan-group`}>
      <span className="step-marker" aria-hidden="true" />
      <div className="repository-scan-group">
        <strong>Repository scans</strong>
        <small>
          {activity.length} with activity · {routine.length} routine
        </small>
        {activity.length > 0 && (
          <section className="repository-scan-section" aria-labelledby="repository-activity-heading">
            <strong id="repository-activity-heading">Activity</strong>
            <ul className="repository-scan-list repository-scan-list--activity">
              {activity.map((pipeline) => (
                <ScanRow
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
          </section>
        )}
        {routine.length > 0 && (
          <details className="routine-scans">
            <summary>
              <strong>Routine inspections</strong>
              <small>{routine.length} completed without downstream work</small>
            </summary>
            <ul className="repository-scan-list repository-scan-list--routine">
              {routine.map((pipeline) => (
                <ScanRow
                  executionHref={executionHref}
                  expanded={expanded}
                  isOpen={false}
                  key={pipeline.scan.id}
                  parentExecutionID={parentExecutionID}
                  pipeline={pipeline}
                  routine
                />
              ))}
            </ul>
          </details>
        )}
      </div>
    </li>
  );
};
