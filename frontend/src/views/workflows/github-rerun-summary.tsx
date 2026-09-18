import type { GitHubRun } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { WorkflowFacts } from "@monitor/views/workflows/workflow-facts";

type GitHubRerunSummaryProps = {
  run: GitHubRun;
};

const rerunLabel = (count: number): string => `${count} ${count === 1 ? "rerun" : "reruns"}`;

const actionLabel = (run: GitHubRun): string => {
  if (run.requested && run.requested_attempt) return `Requested attempt ${run.requested_attempt}`;

  if (run.requested === false && run.current_attempt > run.triggering_attempt) {
    return `No request needed; already at attempt ${run.current_attempt}`;
  }

  if (run.requested === false) return "No rerun requested";

  return "Request outcome pending";
};

const statusLabel = (run: GitHubRun): string => {
  if (run.conclusion) return run.conclusion.replaceAll("_", " ");

  if (run.status) return run.status.replaceAll("_", " ");

  return "Not available";
};

const attemptURL = (run: GitHubRun): string | undefined => {
  if (!run.url) return undefined;

  if (run.current_attempt <= 0) return run.url;

  return `${run.url.replace(/\/$/, "")}/attempts/${run.current_attempt}`;
};

export const GitHubRerunSummary = ({ run }: GitHubRerunSummaryProps): React.JSX.Element => {
  const currentURL = attemptURL(run);

  return (
    <section className="github-rerun" aria-labelledby="github-rerun-heading">
      <div className="github-rerun__heading">
        <h4 id="github-rerun-heading">GitHub workflow</h4>
        {run.refreshed_at ? (
          <small>Refreshed {relativeTime(run.refreshed_at)}</small>
        ) : (
          <small>Last observed data</small>
        )}
      </div>
      {run.url && (
        <a className="inline-link github-rerun__run" href={run.url} rel="noreferrer" target="_blank">
          {run.name || `Run ${run.id}`}
        </a>
      )}
      <WorkflowFacts className="detail-metadata github-rerun__metadata">
        <div>
          <dt>Snapforge action</dt>
          <dd>{actionLabel(run)}</dd>
        </div>
        <div>
          <dt>Detected at</dt>
          <dd>Attempt {run.triggering_attempt || "unknown"}</dd>
        </div>
        <div>
          <dt>Current attempt</dt>
          <dd>
            {currentURL ? (
              <a className="inline-link" href={currentURL} rel="noreferrer" target="_blank">
                Attempt {run.current_attempt}
              </a>
            ) : (
              <>Attempt {run.current_attempt || "unknown"}</>
            )}
          </dd>
        </div>
        <div>
          <dt>Total GitHub reruns</dt>
          <dd>{rerunLabel(run.rerun_count)}</dd>
        </div>
        <div>
          <dt>GitHub status</dt>
          <dd>{statusLabel(run)}</dd>
        </div>
        {run.updated_at && (
          <div>
            <dt>GitHub updated</dt>
            <dd>{relativeTime(run.updated_at)}</dd>
          </div>
        )}
      </WorkflowFacts>
    </section>
  );
};
