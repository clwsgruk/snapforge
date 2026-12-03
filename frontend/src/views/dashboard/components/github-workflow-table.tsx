import { EmptyTableRow } from "@monitor/components/empty-state";
import { StatusIndicator } from "@monitor/components/status-indicator";
import { TableSurface } from "@monitor/components/table-surface";
import type { Dashboard, WorkflowRun } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { attemptURL } from "@monitor/lib/github-run";
import { repositoryName } from "@monitor/lib/repository";
import { failureReason } from "@monitor/views/dashboard/lib/failure-reason";

const roleLabel = (role: string): string =>
  ({
    update: "Update",
    "release-to-candidate": "Release to candidate",
    "promote-to-stable": "Promote to stable",
    "pull-request": "Pull request",
  })[role] ?? role;

type GitHubWorkflowTableProps = {
  dashboard: Dashboard;
  runs: WorkflowRun[];
  variant: "running" | "failed";
};

const activity = (run: WorkflowRun): string =>
  run.status === "queued" ? "Waiting for GitHub Actions to start the run." : "Executing on GitHub Actions.";

export const GitHubWorkflowTable = ({ dashboard, runs, variant }: GitHubWorkflowTableProps): React.JSX.Element => {
  const failed = variant === "failed";

  return (
    <TableSurface className="github-workflow-table-shell">
      <table className={`monitor-table github-workflow-table github-workflow-table--${variant}`}>
        <colgroup>
          <col className="github-workflow-table__work" />
          <col className="github-workflow-table__context" />
          <col className="github-workflow-table__run" />
          <col className="github-workflow-table__status" />
        </colgroup>
        <thead>
          <tr>
            <th>Workflow</th>
            <th>{failed ? "Why it failed" : "Activity"}</th>
            <th>Run</th>
            <th className={failed ? "github-workflow-table__status-cell" : undefined}>Status</th>
          </tr>
        </thead>
        <tbody>
          {runs.length === 0 && (
            <EmptyTableRow columns={4}>
              {failed
                ? "No failed GitHub workflows in the latest observation."
                : "No GitHub workflows are currently running."}
            </EmptyTableRow>
          )}
          {runs.map((run) => {
            const repository = repositoryName(run.repo);
            const url = (failed ? attemptURL(run.repo, run.id, run.run_attempt) : undefined) ?? run.html_url;

            return (
              <tr key={`${run.repo}:${run.id}:${run.run_attempt ?? ""}`}>
                <td data-heading="Workflow">
                  <div className="github-workflow-table__identity">
                    <strong>{repository}</strong>
                    <span className="github-workflow-table__title">
                      {url ? (
                        <a
                          className="app-link github-workflow-table__run-link"
                          href={url}
                          target="_blank"
                          rel="noopener noreferrer"
                          aria-label={`Open ${failed ? "failed" : "running"} workflow for ${repository}`}
                        >
                          {run.display_title ?? run.name}
                        </a>
                      ) : (
                        <span>{run.display_title ?? run.name}</span>
                      )}
                    </span>
                  </div>
                </td>
                <td className="github-workflow-table__reason" data-heading={failed ? "Why it failed" : "Activity"}>
                  {failed ? failureReason(dashboard, run) : activity(run)}
                </td>
                <td data-heading="Run">
                  <div className="github-workflow-table__metadata">
                    <span>{roleLabel(run.role)}</span>
                    <small>
                      Attempt {run.run_attempt ?? 1} · {relativeTime(run.updated_at)}
                    </small>
                  </div>
                </td>
                <td className={failed ? "github-workflow-table__status-cell" : undefined} data-heading="Status">
                  <StatusIndicator
                    tone={failed ? "error" : "information"}
                    label={failed ? (run.conclusion ?? "failed") : (run.status?.replaceAll("_", " ") ?? "in progress")}
                  />
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </TableSurface>
  );
};
