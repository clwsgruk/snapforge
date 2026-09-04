import { Chip } from "@canonical/react-ds-global";
import { useState } from "react";

import type {
  ActionItem,
  Execution,
  ExecutionArtifact,
  ExecutionPage,
  ExecutionRun,
} from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { describeExecution, describeExecutionScope } from "@monitor/views/workflows/execution-descriptions";
import { conciseExecutionError } from "@monitor/views/workflows/execution-error";
import "@monitor/views/workflows/run-history.css";

type Criticality = "success" | "error" | "warning" | "information";

const statusPresentation = (
  status: ExecutionRun["status"],
  needsDecision = false,
): { criticality: Criticality; label: string } => {
  if (needsDecision) return { criticality: "warning", label: "Needs decision" };
  if (status === "failed") return { criticality: "error", label: "Failed" };
  if (status === "completed") return { criticality: "success", label: "Completed" };
  if (status === "cancelled") return { criticality: "warning", label: "Cancelled" };
  if (status === "in-flight") return { criticality: "information", label: "In progress" };
  return { criticality: "information", label: "Unknown" };
};

const repositoryName = (repository: string): string => repository.split("/").at(-1) ?? repository;
const runRepositories = (run: ExecutionRun): string[] => [
  ...new Set(run.executions.map((item) => item.repository).filter(Boolean)),
];
const failedExecutions = (run: ExecutionRun): Execution[] => run.executions.filter((item) => item.status === "failed");
const activeExecutions = (run: ExecutionRun): Execution[] =>
  run.executions.filter((item) => ["queued", "running", "retrying"].includes(item.status));
const waitingExecutions = (run: ExecutionRun, actions: ActionItem[]): Execution[] => {
  const pending = new Set(
    actions.filter((action) => action.state === "pending" && action.execution_id).map((action) => action.execution_id),
  );
  return activeExecutions(run).filter((execution) => pending.has(execution.id));
};
const agentArtifacts = (run: ExecutionRun): ExecutionArtifact[] =>
  run.artifacts.filter((artifact) => artifact.kind === "agent-log" && artifact.summary);
const patchArtifacts = (run: ExecutionRun): ExecutionArtifact[] =>
  run.artifacts.filter((artifact) => artifact.kind === "patch");
const artifactRepository = (artifact: ExecutionArtifact, run: ExecutionRun): string =>
  artifact.repository || run.root.repository;
const runUpdatedAt = (run: ExecutionRun): string =>
  run.executions.reduce(
    (latest, item) => (Date.parse(item.updated_at) > Date.parse(latest) ? item.updated_at : latest),
    run.root.updated_at,
  );

const outcomePresentation = (
  artifact: ExecutionArtifact,
  run: ExecutionRun,
): { criticality: Criticality; label: string } => {
  if (artifact.disposition === "needs-triage") return { criticality: "error", label: "Needs triage" };
  if (artifact.disposition === "blocked") return { criticality: "warning", label: "Blocked" };
  if (artifact.disposition === "no-change-required") return { criticality: "success", label: "No change needed" };
  const repository = artifactRepository(artifact, run);
  const hasPatch = patchArtifacts(run).some(
    (patch) => artifactRepository(patch, run) === repository || patch.execution_id === artifact.execution_id,
  );
  return hasPatch || artifact.disposition === "change-proposed"
    ? { criticality: "warning", label: "Review change" }
    : { criticality: "success", label: "No change proposed" };
};

const runOutcomeText = (run: ExecutionRun, actions: ActionItem[]): string => {
  const failed = failedExecutions(run).length;
  const waiting = waitingExecutions(run, actions).length;
  const active = activeExecutions(run).length - waiting;
  const patches = patchArtifacts(run).length;
  const agents = agentArtifacts(run).length;
  const parts: string[] = [];
  if (failed > 0) parts.push(`${failed} failed`);
  if (waiting > 0) parts.push(`${waiting} ${waiting === 1 ? "needs" : "need"} your decision`);
  if (active > 0) parts.push(`${active} active`);
  if (patches > 0) parts.push(`${patches} ${patches === 1 ? "change" : "changes"} proposed`);
  if (agents > 0) parts.push(`${agents} agent ${agents === 1 ? "result" : "results"}`);
  if (parts.length > 0) return parts.join(" · ");
  const executions = run.executions.length;
  return `${executions} ${executions === 1 ? "execution" : "executions"} · no action required`;
};

const RunOutcomes = ({ run }: { run: ExecutionRun }): React.JSX.Element => {
  const agents = agentArtifacts(run);
  const failures = failedExecutions(run);
  if (agents.length === 0 && failures.length === 0) {
    return <p className="run-history__routine">No failures or proposed changes were produced by this run.</p>;
  }
  return (
    <div className="run-outcomes">
      {agents.length > 0 && (
        <section aria-label="Agent results">
          <h4>Agent results</h4>
          <ul>
            {agents.map((artifact) => {
              const disposition = outcomePresentation(artifact, run);
              const repository = artifactRepository(artifact, run);
              const patch = patchArtifacts(run).find(
                (candidate) =>
                  artifactRepository(candidate, run) === repository || candidate.execution_id === artifact.execution_id,
              );
              return (
                <li key={artifact.id}>
                  <div className="run-outcome__heading">
                    <strong>{repositoryName(repository)}</strong>
                    <Chip criticality={disposition.criticality} value={disposition.label} />
                  </div>
                  <p>{artifact.summary}</p>
                  <div className="run-outcome__links">
                    {patch && (
                      <a href={patch.url} target="_blank" rel="noreferrer">
                        View patch
                      </a>
                    )}
                    <a href={artifact.url} target="_blank" rel="noreferrer">
                      View agent log
                    </a>
                  </div>
                </li>
              );
            })}
          </ul>
        </section>
      )}
      {failures.length > 0 && (
        <section aria-label="Failed work">
          <h4>Failed work</h4>
          <ul>
            {failures.map((item) => (
              <li className="run-outcome--failure" key={item.id}>
                <strong>{describeExecutionScope(item.kind, item.repository)}</strong>
                <span>{describeExecution(item.kind).title}</span>
                {item.error && <p>{conciseExecutionError(item.error)}</p>}
              </li>
            ))}
          </ul>
        </section>
      )}
    </div>
  );
};

export const LatestRunSummary = ({
  run,
  actions,
  onSelect,
}: {
  run: ExecutionRun;
  actions: ActionItem[];
  onSelect: (id: string) => void;
}): React.JSX.Element => {
  const status = statusPresentation(run.status, waitingExecutions(run, actions).length > 0);
  const repositories = runRepositories(run);
  const failures = failedExecutions(run);
  const agents = agentArtifacts(run);
  return (
    <section className={`latest-run latest-run--${run.status}`} aria-labelledby="latest-run-heading">
      <div className="latest-run__heading">
        <div>
          <span className="eyebrow">Latest parent run</span>
          <h2 id="latest-run-heading">{describeExecution(run.root.kind).title}</h2>
        </div>
        <Chip criticality={status.criticality} value={status.label} />
      </div>
      <dl className="latest-run__metrics">
        <div>
          <dt>Started</dt>
          <dd>{relativeTime(run.root.started_at || run.root.created_at)}</dd>
        </div>
        <div>
          <dt>Repositories</dt>
          <dd>{repositories.length}</dd>
        </div>
        <div>
          <dt>Failed work</dt>
          <dd>{failures.length}</dd>
        </div>
        <div>
          <dt>Agent results</dt>
          <dd>{agents.length}</dd>
        </div>
      </dl>
      <div className="latest-run__footer">
        <strong>{runOutcomeText(run, actions)}</strong>
        <button className="inline-link" type="button" onClick={() => onSelect(run.root.id)}>
          Inspect latest run
        </button>
      </div>
    </section>
  );
};

export const RunHistory = ({
  data,
  actions,
  selectedID,
  onSelect,
}: {
  data: ExecutionPage;
  actions: ActionItem[];
  selectedID: string | null;
  onSelect: (id: string) => void;
}): React.JSX.Element => {
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  const toggle = (id: string): void =>
    setExpanded((current) => {
      const next = new Set(current);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  return (
    <>
      <div className="run-history-heading">
        <div>
          <span className="eyebrow">Durable parent runs</span>
          <h2 id="workflow-list-heading">Run history</h2>
        </div>
        <span className="muted">Page {data.page}</span>
      </div>
      <div className="workflow-table-shell">
        <table className="monitor-table parent-run-table">
          <thead>
            <tr>
              <th>Parent run</th>
              <th>Outcome</th>
              <th>Status</th>
              <th>Updated</th>
            </tr>
          </thead>
          {data.runs.map((run) => {
            const isExpanded = expanded.has(run.root.id);
            const status = statusPresentation(run.status, waitingExecutions(run, actions).length > 0);
            const repositoryCount = runRepositories(run).length;
            const title = describeExecution(run.root.kind).title;
            return (
              <tbody className={run.root.id === selectedID ? "is-selected" : undefined} key={run.root.id}>
                <tr
                  aria-label={`Open details for ${title}`}
                  className="parent-run-row"
                  onClick={() => onSelect(run.root.id)}
                  onKeyDown={(event) => {
                    if (event.target !== event.currentTarget || (event.key !== "Enter" && event.key !== " ")) return;
                    event.preventDefault();
                    onSelect(run.root.id);
                  }}
                  tabIndex={0}
                >
                  <td>
                    <div className="parent-run-primary">
                      <button
                        aria-controls={`run-${run.root.id}`}
                        aria-expanded={isExpanded}
                        aria-label={`${isExpanded ? "Collapse" : "Expand"} ${title}`}
                        className="parent-run-toggle"
                        onClick={(event) => {
                          event.stopPropagation();
                          toggle(run.root.id);
                        }}
                        type="button"
                      >
                        <span className="parent-run-toggle__marker" aria-hidden="true" />
                      </button>
                      <span className="parent-run-identity">
                        <strong>{title}</strong>
                        <small>
                          {repositoryCount} {repositoryCount === 1 ? "repository" : "repositories"} ·{" "}
                          {run.executions.length} {run.executions.length === 1 ? "work item" : "work items"}
                        </small>
                      </span>
                    </div>
                  </td>
                  <td className="parent-run-table__outcome">{runOutcomeText(run, actions)}</td>
                  <td>
                    <Chip criticality={status.criticality} value={status.label} />
                  </td>
                  <td>{relativeTime(runUpdatedAt(run))}</td>
                </tr>
                {isExpanded && (
                  <tr className="parent-run-details" id={`run-${run.root.id}`}>
                    <td colSpan={4}>
                      <RunOutcomes run={run} />
                    </td>
                  </tr>
                )}
              </tbody>
            );
          })}
        </table>
      </div>
    </>
  );
};
