import type { Dashboard, WorkflowRun } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { attemptURL, runURL } from "@monitor/lib/github-run";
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

type ActivityRun = WorkflowRun & { rerun_requested_at?: string };

type GitHubWorkflowTableProps = {
  dashboard: Dashboard;
  runs: ActivityRun[];
  variant: "activity" | "failed";
};

const activity = (run: ActivityRun): string => {
  if (run.rerun_requested_at) return "Awaiting the next observation from GitHub.";

  return run.status === "in_progress" ? "Executing on GitHub Actions." : "Waiting for GitHub Actions to start the run.";
};

export const GitHubWorkflowTable = ({ dashboard, runs, variant }: GitHubWorkflowTableProps): React.JSX.Element => {
  const failed = variant === "failed";

  return (
    <DashboardTable
      label={failed ? "Failed GitHub workflows" : "GitHub workflow activity"}
      headings={["Workflow", failed ? "Why it failed" : "Activity", "Run"]}
      emptyMessage={failed ? "No failed GitHub workflows." : "No active workflows or requested reruns."}
    >
      {runs.map((run) => {
        const repository = repositoryName(run.repo);
        const requestedAt = run.rerun_requested_at;
        const observedURL = (failed ? attemptURL(run.repo, run.id, run.run_attempt) : undefined) ?? run.html_url;
        const url = requestedAt ? runURL(run.repo, run.id) : observedURL;
        const status = failed ? (run.conclusion ?? "failed") : (run.status ?? "in progress");

        return (
          <DashboardTableRow
            key={`${run.repo}:${run.id}:${run.run_attempt ?? ""}`}
            label={requestedAt ? "Rerun requested" : status}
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
                      aria-label={`Open ${failed ? "failed workflow" : "workflow run"} for ${repository}`}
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
                  {requestedAt
                    ? `Requested ${relativeTime(requestedAt)} after attempt ${run.run_attempt ?? 1}`
                    : `Attempt ${run.run_attempt ?? 1} · ${relativeTime(run.updated_at)}`}
                </small>
              </div>
            </td>
          </DashboardTableRow>
        );
      })}
    </DashboardTable>
  );
};
