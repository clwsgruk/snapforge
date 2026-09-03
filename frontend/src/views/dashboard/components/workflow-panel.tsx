import { Card, Cards, Chip, Tabs } from "@canonical/react-ds-global";
import type { Dispatch, MouseEvent, SetStateAction } from "react";

import { ExternalLink } from "@monitor/views/dashboard/components/external-link";
import type { Dashboard, WorkflowRun } from "@monitor/views/dashboard/dashboard.types";
import { relativeTime, roleLabel } from "@monitor/views/dashboard/lib/format";

export type WorkflowView = "failures" | "active" | "review";

type WorkflowPanelProps = {
  dashboard: Dashboard;
  runs: WorkflowRun[];
  query: string;
  view: WorkflowView;
  reviewCount: number;
  onQueryChange: Dispatch<SetStateAction<string>>;
  onViewChange: Dispatch<SetStateAction<WorkflowView>>;
};

const RunTable = ({ runs, empty }: { runs: WorkflowRun[]; empty: string }): React.JSX.Element => {
  if (runs.length === 0) {
    return (
      <div className="empty-state" role="status">
        <strong>{empty}</strong>
        <p>No matching workflow runs in the latest observation.</p>
      </div>
    );
  }
  return (
    <div className="table-scroll" tabIndex={0} aria-label="Workflow runs">
      <table className="monitor-table" aria-live="polite">
        <thead>
          <tr>
            <th>Repository</th>
            <th>Workflow</th>
            <th>Result</th>
            <th>Last run</th>
          </tr>
        </thead>
        <tbody>
          {runs.map((run) => (
            <tr key={`${run.repo}:${run.id}`}>
              <td data-heading="Repository">
                <strong>{run.repo.replace("snapcrafters/", "")}</strong>
              </td>
              <td data-heading="Workflow">
                <ExternalLink url={run.html_url} label={roleLabel(run.role)} />
              </td>
              <td data-heading="Result">
                <Chip
                  className="status-chip"
                  criticality={run.conclusion === "failure" ? "error" : "information"}
                  value={run.conclusion ?? run.status ?? "unknown"}
                />
              </td>
              <td data-heading="Last run" className="run-meta">
                <span>{relativeTime(run.updated_at ?? run.created_at)}</span>
                <span className="run-attempt">Attempt {run.run_attempt ?? "—"}</span>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
};

const ReviewQueue = ({ dashboard, reviewCount }: { dashboard: Dashboard; reviewCount: number }): React.JSX.Element => (
  <div className="review-grid-shell grid">
    <Cards cardSpan={6} className="review-grid">
      {dashboard.classifications
        .filter((item) => item.needs_human)
        .map((item) => (
          <Card key={`${item.repo}:${item.run_url}`}>
            <Card.Header>
              <h3>{item.repo.replace("snapcrafters/", "")}</h3>
            </Card.Header>
            <Card.Content>
              <p className="review-metadata review-metadata--warning">
                <strong>Needs review</strong>
                <span>{item.class}</span>
              </p>
              <p>{item.root_cause_summary}</p>
              <p className="muted">Recommended: {item.recommended_action}</p>
            </Card.Content>
          </Card>
        ))}
      {dashboard.config_errors.map((item, index) => (
        <Card key={`${item.scope ?? "config"}:${index}`}>
          <Card.Header>
            <h3>Configuration error</h3>
          </Card.Header>
          <Card.Content>
            <p className="review-metadata review-metadata--error">
              <strong>Configuration error</strong>
              <span>{item.scope ?? "config"}</span>
            </p>
            <p>
              <ExternalLink url={item.url} label={item.message} />
            </p>
          </Card.Content>
        </Card>
      ))}
      {reviewCount === 0 && (
        <div className="empty-state" role="status">
          <strong>Review queue is clear</strong>
          <p>No classifications or collection errors need manual review.</p>
        </div>
      )}
    </Cards>
  </div>
);

export const WorkflowPanel = ({
  dashboard,
  runs,
  query,
  view,
  reviewCount,
  onQueryChange,
  onViewChange,
}: WorkflowPanelProps): React.JSX.Element => {
  const selectView = (event: MouseEvent<HTMLElement>): void => {
    if (!(event.target instanceof HTMLElement)) return;
    const link = event.target.closest("a[href]");
    const nextView = link?.getAttribute("href")?.slice(1);
    if (nextView !== "failures" && nextView !== "active" && nextView !== "review") return;
    event.preventDefault();
    onViewChange(nextView);
  };

  return (
    <section className="workspace-panel" id="workflows" aria-labelledby="workflow-heading">
      <div className="workspace-panel__header">
        <div>
          <h2 id="workflow-heading">Workflow health</h2>
          <p>Current runs and findings from the latest observation.</p>
        </div>
        <form role="search" onSubmit={(event) => event.preventDefault()}>
          <input
            aria-label="Filter repositories and workflows"
            onChange={(event) => onQueryChange(event.target.value)}
            placeholder="Filter workflows"
            type="search"
            value={query}
          />
        </form>
      </div>
      <Tabs
        aria-label="Workflow view"
        className="view-switcher"
        currentUrl={`#${view}`}
        navigationRoot={{
          key: "workflow-views",
          items: [
            { url: "#failures", label: `Failed ${dashboard.failed_runs.length}` },
            { url: "#active", label: `Running ${dashboard.in_progress_runs.length}` },
            { url: "#review", label: `Needs review ${reviewCount}` },
          ],
        }}
        onClick={selectView}
      />
      <div className="workspace-panel__body">
        {view === "review" ? (
          <ReviewQueue dashboard={dashboard} reviewCount={reviewCount} />
        ) : (
          <RunTable runs={runs} empty={view === "active" ? "No active runs" : "No current failures"} />
        )}
      </div>
    </section>
  );
};
