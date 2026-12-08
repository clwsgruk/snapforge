import type { Dashboard, WorkflowRun } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { attemptURL, runURL } from "@monitor/lib/github-run";
import { repositoryName } from "@monitor/lib/repository";
import { failureReason } from "@monitor/views/dashboard/lib/failure-reason";

import { DashboardIdentityCell, DashboardMetadataCell, DashboardTable, DashboardTableRow } from "./dashboard-table";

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
            <DashboardIdentityCell
              repository={repository}
              title={run.display_title ?? run.name}
              url={url}
              linkLabel={`Open ${failed ? "failed workflow" : "workflow run"} for ${repository}`}
            />
            <td className="dashboard-table__context">{failed ? failureReason(dashboard, run) : activity(run)}</td>
            <DashboardMetadataCell
              value={roleLabel(run.role)}
              detail={
                requestedAt
                  ? `Requested ${relativeTime(requestedAt)} after attempt ${run.run_attempt ?? 1}`
                  : `Attempt ${run.run_attempt ?? 1} · ${relativeTime(run.updated_at)}`
              }
            />
          </DashboardTableRow>
        );
      })}
    </DashboardTable>
  );
};
