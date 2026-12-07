import { useCallback } from "react";

import { navigate, useLocation } from "@monitor/app/router";
import type { Dashboard, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { DisabledWorkflows } from "@monitor/views/dashboard/components/disabled-workflows";
import { ExternalLink } from "@monitor/views/dashboard/components/external-link";
import { GitHubItemTable } from "@monitor/views/dashboard/components/github-item-table";
import { GitHubWorkflowTable } from "@monitor/views/dashboard/components/github-workflow-table";
import { RepairStatus } from "@monitor/views/dashboard/components/repair-status";
import { SnapshotDecisions } from "@monitor/views/dashboard/components/snapshot-decisions";
import { useDecisionRequests } from "@monitor/views/dashboard/hooks/use-decision-requests";
import { dashboardDetailURL } from "@monitor/views/dashboard/lib/dashboard-detail-url";
import { OperationDetailView } from "@monitor/views/workflows/operation-detail";
import "@monitor/views/dashboard/dashboard.css";

type DashboardPageProps = { dashboard: Dashboard | null; onChanged: () => void };

const GitHubActivity = ({ dashboard }: { dashboard: Dashboard }): React.JSX.Element => (
  <>
    <section className="attention-panel" aria-labelledby="running-github-heading">
      <div className="section-heading">
        <h2 id="running-github-heading">GitHub workflow activity</h2>
        <span className="section-link">
          <ExternalLink url="https://github.com/orgs/snapcrafters/actions" label="View GitHub Actions" />
        </span>
      </div>
      <GitHubWorkflowTable
        dashboard={dashboard}
        runs={[...dashboard.in_progress_runs, ...dashboard.requested_reruns]}
        variant="activity"
      />
    </section>
    <section className="attention-panel" aria-labelledby="failures-heading">
      <div className="section-heading">
        <div>
          <span className="eyebrow">Current signal</span>
          <h2 id="failures-heading">Failed GitHub workflows</h2>
        </div>
      </div>
      <GitHubWorkflowTable dashboard={dashboard} runs={dashboard.failed_runs} variant="failed" />
    </section>
    <section className="attention-panel" aria-labelledby="testing-issues-heading">
      <div className="section-heading">
        <div>
          <span className="eyebrow">Repository testing</span>
          <h2 id="testing-issues-heading">Testing issues</h2>
        </div>
      </div>
      <GitHubItemTable
        items={dashboard.testing_issues}
        variant="testing-issue"
        commentTimes={dashboard.comment_recorded_at}
      />
    </section>
    <section className="attention-panel" aria-labelledby="pull-requests-heading">
      <div className="section-heading">
        <div>
          <span className="eyebrow">Proposed changes</span>
          <h2 id="pull-requests-heading">Open pull requests</h2>
        </div>
      </div>
      <GitHubItemTable
        items={dashboard.pull_requests}
        variant="pull-request"
        commentTimes={dashboard.comment_recorded_at}
      />
    </section>
  </>
);

const overviewRepairs = (operations: SnapshotOperation[]): SnapshotOperation[] => {
  const dismissed = new Set<string>();

  for (const item of operations) {
    if (item.kind === "decision" && item.outcome === "dismissed" && item.intent?.action === "dismiss") {
      dismissed.add(item.intent.subject_id);
    }
  }

  return operations.filter((item) => item.kind === "repair" && !dismissed.has(item.id));
};

const DashboardOverview = ({
  dashboard,
  onChanged,
}: {
  dashboard: Dashboard;
  onChanged: () => void;
}): React.JSX.Element => {
  const { search } = useLocation();
  const params = new URLSearchParams(search);
  const cardID = params.get("action");
  const selectedID = params.get("operation");
  const expanded = Boolean(selectedID && params.get("display") === "full");
  const requests = useDecisionRequests(dashboard, onChanged);
  const repairs = overviewRepairs(dashboard.operations);
  const close = useCallback((): void => navigate(dashboardDetailURL(cardID)), [cardID]);
  const operationHref = (id: string, full = false): string => dashboardDetailURL(cardID, id, full);

  return (
    <>
      <div className="dashboard-overview" hidden={expanded}>
        {dashboard.stale && (
          <div className="notification snapshot-cache-warning" role="alert">
            <strong>Showing a stale cached snapshot</strong>
            <span>{dashboard.fetch_error ?? "GitHub could not be reached on the latest browser refresh."}</span>
          </div>
        )}
        {!dashboard.trusted && (
          <div className="notification negative" role="alert">
            <strong>Untrusted data-branch snapshot</strong>
            <span>{dashboard.trust_warning ?? "The head commit is not verified. Snapshot actions are disabled."}</span>
          </div>
        )}
        <SnapshotDecisions repairs={repairs} dashboard={dashboard} requests={requests} expanded={cardID} />
        <RepairStatus repairs={repairs} operationHref={operationHref} />
        <GitHubActivity dashboard={dashboard} />
        <DisabledWorkflows dashboard={dashboard} submissions={requests.submissions} />
      </div>
      {selectedID && (
        <div className="dashboard-operation">
          <OperationDetailView
            revision={dashboard.data_sha}
            controllerRepository={dashboard.controller_repository}
            expanded={expanded}
            indexLabel="dashboard"
            selectedID={selectedID}
            operations={dashboard.operations}
            operation={dashboard.operations.find((op) => op.id === selectedID)}
            operationHref={operationHref}
            onClose={close}
          />
        </div>
      )}
    </>
  );
};

const DashboardPage = ({ dashboard, onChanged }: DashboardPageProps): React.JSX.Element =>
  dashboard ? <DashboardOverview dashboard={dashboard} onChanged={onChanged} /> : <></>;

export default DashboardPage;
