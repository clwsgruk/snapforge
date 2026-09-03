import type { Dispatch, SetStateAction } from "react";

import { ExternalLink } from "@monitor/views/dashboard/components/external-link";
import type { Dashboard, WorkflowRun } from "@monitor/views/dashboard/dashboard.types";
import { Button, Card, Chip, EmptyState, Icon, SearchBox } from "@monitor/views/dashboard/lib/canonical";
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
      <EmptyState image={<Icon name="success" />} title={empty}>
        <p>No matching workflow runs in the latest observation.</p>
      </EmptyState>
    );
  }
  return (
    <div className="table-scroll" tabIndex={0} aria-label="Workflow runs">
      <table className="p-table--mobile-card monitor-table" aria-live="polite">
        <thead>
          <tr>
            <th>Repository</th>
            <th>Workflow</th>
            <th>Status</th>
            <th>Updated</th>
            <th className="u-align--right">Attempt</th>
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
              <td data-heading="Status">
                <Chip
                  appearance={run.conclusion === "failure" ? "negative" : "information"}
                  isDense
                  isInline
                  isReadOnly
                  value={run.conclusion ?? run.status ?? "unknown"}
                />
              </td>
              <td data-heading="Updated">{relativeTime(run.updated_at ?? run.created_at)}</td>
              <td data-heading="Attempt" className="u-align--right tabular">
                {run.run_attempt ?? "—"}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
};

const ReviewQueue = ({ dashboard, reviewCount }: { dashboard: Dashboard; reviewCount: number }): React.JSX.Element => (
  <div className="review-grid">
    {dashboard.classifications
      .filter((item) => item.needs_human)
      .map((item) => (
        <Card key={`${item.repo}:${item.run_url}`} title={item.repo.replace("snapcrafters/", "")}>
          <Chip appearance="caution" isDense isReadOnly value={item.class} />
          <p>{item.root_cause_summary}</p>
          <p className="muted">Recommended: {item.recommended_action}</p>
        </Card>
      ))}
    {dashboard.config_errors.map((item, index) => (
      <Card key={`${item.scope ?? "config"}:${index}`} title="Configuration error">
        <Chip appearance="negative" isDense isReadOnly value={item.scope ?? "config"} />
        <p>
          <ExternalLink url={item.url} label={item.message} />
        </p>
      </Card>
    ))}
    {reviewCount === 0 && (
      <EmptyState image={<Icon name="success" />} title="Review queue is clear">
        <p>No classifications or collection errors need manual review.</p>
      </EmptyState>
    )}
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
}: WorkflowPanelProps): React.JSX.Element => (
  <section className="workspace-panel" id="workflows" aria-labelledby="workflow-heading">
    <div className="workspace-panel__header">
      <div>
        <h2 id="workflow-heading">Workflow health</h2>
        <p>Current runs and findings from the latest observation.</p>
      </div>
      <form role="search" onSubmit={(event) => event.preventDefault()}>
        <SearchBox
          aria-label="Filter repositories and workflows"
          externallyControlled
          onChange={onQueryChange}
          onClear={() => onQueryChange("")}
          placeholder="Filter workflows"
          value={query}
        />
      </form>
    </div>
    <div className="view-switcher" role="group" aria-label="Workflow view">
      <Button
        appearance={view === "failures" ? "brand" : "base"}
        aria-pressed={view === "failures"}
        onClick={() => onViewChange("failures")}
      >
        Failures ({dashboard.failed_runs.length})
      </Button>
      <Button
        appearance={view === "active" ? "brand" : "base"}
        aria-pressed={view === "active"}
        onClick={() => onViewChange("active")}
      >
        In progress ({dashboard.in_progress_runs.length})
      </Button>
      <Button
        appearance={view === "review" ? "brand" : "base"}
        aria-pressed={view === "review"}
        onClick={() => onViewChange("review")}
      >
        Review queue ({reviewCount})
      </Button>
    </div>
    <div className="workspace-panel__body">
      {view === "review" ? (
        <ReviewQueue dashboard={dashboard} reviewCount={reviewCount} />
      ) : (
        <RunTable runs={runs} empty={view === "active" ? "No active runs" : "No current failures"} />
      )}
    </div>
  </section>
);
