import { EmptyTableRow } from "@monitor/components/empty-state";
import { StatusIndicator } from "@monitor/components/status-indicator";
import { TableDetailButton } from "@monitor/components/table-detail-button";
import { TableSurface } from "@monitor/components/table-surface";
import type {
  ActionItem,
  Execution,
  ExecutionArtifact,
  ExecutionPage,
  ExecutionRun,
} from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { describeExecution } from "@monitor/views/workflows/execution-descriptions";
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

const currentArtifacts = (run: ExecutionRun): ExecutionArtifact[] => {
  if (!run.remediations?.length) return run.artifacts;

  const grouped = new Set(
    run.remediations.flatMap((remediation) =>
      remediation.attempts.flatMap((attempt) => attempt.artifacts.map((artifact) => artifact.id)),
    ),
  );

  return [
    ...run.artifacts.filter((artifact) => !grouped.has(artifact.id)),
    ...run.remediations.flatMap((remediation) => remediation.attempts.at(-1)?.artifacts ?? []),
  ];
};

const agentArtifacts = (run: ExecutionRun): ExecutionArtifact[] =>
  currentArtifacts(run).filter((artifact) => artifact.kind === "agent-log" && artifact.summary);

const patchArtifacts = (run: ExecutionRun): ExecutionArtifact[] =>
  currentArtifacts(run).filter((artifact) => artifact.kind === "patch");

const runStartedAt = (run: ExecutionRun): string => run.root.started_at || run.root.created_at;

const runOutcomeText = (run: ExecutionRun, actions: ActionItem[]): string => {
  const failed = failedExecutions(run).length;
  const waiting = waitingExecutions(run, actions).length;
  const active = activeExecutions(run).length - waiting;
  const patches = patchArtifacts(run).length;
  const agents = agentArtifacts(run).length;
  const attempts = run.remediations?.reduce((total, remediation) => total + remediation.attempts.length, 0) ?? 0;
  const parts: string[] = [];

  if (failed > 0) parts.push(`${failed} failed`);

  if (waiting > 0) parts.push(`${waiting} ${waiting === 1 ? "needs" : "need"} your decision`);

  if (active > 0) parts.push(`${active} active`);

  if (patches > 0) parts.push(`${patches} ${patches === 1 ? "change" : "changes"} proposed`);

  if (attempts > 0) parts.push(`${attempts} agent ${attempts === 1 ? "attempt" : "attempts"}`);
  else if (agents > 0) parts.push(`${agents} agent ${agents === 1 ? "result" : "results"}`);

  if (parts.length > 0) return parts.join(" · ");

  const executions = run.executions.length;

  return `${executions} ${executions === 1 ? "execution" : "executions"} · no action required`;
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
        <StatusIndicator tone={status.criticality} label={status.label} />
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
  emptyMessage = "No runs yet.",
  selectedID,
  onSelect,
}: {
  data: ExecutionPage;
  actions: ActionItem[];
  emptyMessage?: string;
  selectedID: string | null;
  onSelect: (id: string) => void;
}): React.JSX.Element => {
  return (
    <>
      <div className="run-history-heading">
        <div>
          <span className="eyebrow">Durable parent runs</span>
          <h2 id="workflow-list-heading">Run history</h2>
        </div>
        {data.runs.length > 0 && <span className="muted">Page {data.page}</span>}
      </div>
      <TableSurface className="workflow-table-shell">
        <table className="monitor-table parent-run-table">
          <thead>
            <tr>
              <th>Parent run</th>
              <th>Outcome</th>
              <th>Status</th>
              <th>Started</th>
            </tr>
          </thead>
          {data.runs.length === 0 && (
            <tbody>
              <EmptyTableRow columns={4}>{emptyMessage}</EmptyTableRow>
            </tbody>
          )}
          {data.runs.map((run) => {
            const status = statusPresentation(run.status, waitingExecutions(run, actions).length > 0);
            const repositoryCount = runRepositories(run).length;
            const title = describeExecution(run.root.kind).title;
            const startedAt = runStartedAt(run);

            return (
              <tbody key={run.root.id}>
                <tr
                  aria-label={`Open details for ${title}`}
                  className={`parent-run-row detail-row${run.root.id === selectedID ? " is-selected" : ""}`}
                  onClick={(event) => {
                    event.currentTarget.querySelector("button")?.focus();
                    onSelect(run.root.id);
                  }}
                >
                  <td>
                    <span className="parent-run-identity">
                      <TableDetailButton
                        aria-label={`Open details for ${title}`}
                        onClick={(event) => {
                          event.stopPropagation();
                          event.currentTarget.focus();
                          onSelect(run.root.id);
                        }}
                      >
                        {title}
                      </TableDetailButton>
                      <small>
                        {repositoryCount} {repositoryCount === 1 ? "repository" : "repositories"} ·{" "}
                        {run.executions.length} {run.executions.length === 1 ? "work item" : "work items"}
                      </small>
                    </span>
                  </td>
                  <td className="parent-run-table__outcome">{runOutcomeText(run, actions)}</td>
                  <td>
                    <StatusIndicator tone={status.criticality} label={status.label} />
                  </td>
                  <td>
                    <time dateTime={startedAt} title={startedAt}>
                      {relativeTime(startedAt)}
                    </time>
                  </td>
                </tr>
              </tbody>
            );
          })}
        </table>
      </TableSurface>
    </>
  );
};
