import { Chip } from "@canonical/react-ds-global";

import type { ClassificationRevision, Dashboard, WorkflowRun } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { repositoryName } from "@monitor/lib/repository";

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

const firstSentence = (text: string): string => {
  const sentence =
    text
      .trim()
      .match(/^.*?[.!?](?:\s|$)/)?.[0]
      ?.trim() ?? text.trim();
  if (sentence.length <= 110) return sentence;
  const shortened = sentence.slice(0, 107).replace(/\s+\S*$/, "");
  return `${shortened}…`;
};

const classifiedReason = (classification: ClassificationRevision): string => {
  const evidence = classification.evidence.join(" ");
  const unsupportedBase = evidence.match(/Base '([^']+)' is not supported/);
  if (unsupportedBase?.[1]) return `Build service Snapcraft does not support ${unsupportedBase[1]}.`;
  if (/maximum execution time of 6h0m0s/i.test(evidence)) return "GitHub Actions timed out after 6 hours.";
  if (/Cannot use --build-on, architecture list is already set/i.test(evidence))
    return "Snapcraft rejected conflicting architecture and build-on settings.";
  if (/file '.+\.snap' does not exist/i.test(evidence))
    return "The remote build did not produce the expected snap artifact.";
  if (/SSLEOFError|UNEXPECTED_EOF_WHILE_READING/i.test(evidence))
    return "Snapcraft lost its connection to a remote service.";
  const summary = classification.summary.replace(/^The finding persisted after its single automatic rerun\.\s*/, "");
  return firstSentence(summary);
};

const failureReason = (dashboard: Dashboard, run: WorkflowRun): string => {
  const finding = dashboard.findings?.find(
    (item) => item.kind === "failed-run" && item.status === "open" && item.source_url === run.html_url,
  );
  if (finding) {
    let classification: ClassificationRevision | undefined;
    for (const item of dashboard.classification_history ?? []) {
      if (item.finding_id === finding.id && (!classification || item.revision > classification.revision)) {
        classification = item;
      }
    }
    if (classification) return classifiedReason(classification);
  }
  const legacy = dashboard.classifications.find(
    (item) => item.run_url === run.html_url || (!run.html_url && item.repo === run.repo),
  );
  if (legacy?.root_cause_summary) return firstSentence(legacy.root_cause_summary);
  if (run.conclusion === "cancelled")
    return "The workflow was cancelled before completing; no cause has been recorded yet.";
  return "A failure explanation has not been recorded yet.";
};

const activity = (run: WorkflowRun): string =>
  run.status === "queued" ? "Waiting for GitHub Actions to start the run." : "Executing on GitHub Actions.";

export const GitHubWorkflowTable = ({ dashboard, runs, variant }: GitHubWorkflowTableProps): React.JSX.Element => {
  const failed = variant === "failed";
  return (
    <div className="github-workflow-table-shell">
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
          {runs.map((run) => {
            const repository = repositoryName(run.repo);
            return (
              <tr key={`${run.repo}:${run.id}`}>
                <td data-heading="Workflow">
                  <div className="github-workflow-table__identity">
                    <strong>{repository}</strong>
                    <span className="github-workflow-table__title">
                      {run.html_url ? (
                        <a
                          className="app-link github-workflow-table__run-link"
                          href={run.html_url}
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
                  <Chip
                    criticality={failed ? "error" : "information"}
                    value={failed ? (run.conclusion ?? "failed") : (run.status?.replaceAll("_", " ") ?? "in progress")}
                  />
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
      {runs.length === 0 && (
        <p className="muted github-workflow-table__empty">
          {failed
            ? "No failed GitHub workflows in the latest observation."
            : "No GitHub workflows are currently running."}
        </p>
      )}
    </div>
  );
};
