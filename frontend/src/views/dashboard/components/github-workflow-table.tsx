import type { Dashboard, WorkflowRun } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { attemptURL } from "@monitor/lib/github-run";
import { repositoryName } from "@monitor/lib/repository";
import { failureReason } from "@monitor/views/dashboard/lib/failure-reason";

import { DashboardTable, DashboardTableRow } from "./dashboard-table";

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
    <DashboardTable
      label={failed ? "Failed GitHub workflows" : "GitHub workflows currently running"}
      headings={["Workflow", failed ? "Why it failed" : "Activity", "Run"]}
      emptyMessage={
        failed ? "No failed GitHub workflows in the latest observation." : "No GitHub workflows are currently running."
      }
    >
      {runs.map((run) => {
        const repository = repositoryName(run.repo);
        const url = (failed ? attemptURL(run.repo, run.id, run.run_attempt) : undefined) ?? run.html_url;

        return (
          <DashboardTableRow
            key={`${run.repo}:${run.id}:${run.run_attempt ?? ""}`}
            label={failed ? (run.conclusion ?? "failed") : (run.status ?? "in progress")}
            tone={failed ? "error" : "information"}
          >
            <td>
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
            <td className="github-workflow-table__reason">{failed ? failureReason(dashboard, run) : activity(run)}</td>
            <td>
              <div className="github-workflow-table__metadata">
                <span>{roleLabel(run.role)}</span>
                <small>
                  Attempt {run.run_attempt ?? 1} · {relativeTime(run.updated_at)}
                </small>
              </div>
            </td>
          </DashboardTableRow>
        );
      })}
    </DashboardTable>
  );
};
