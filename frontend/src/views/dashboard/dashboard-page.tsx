import { useCallback } from "react";

import { AppLink, closeHistory, openHistoryRow, useLocation } from "@monitor/app/router";
import { OperationDetailView } from "@monitor/components/operation/operation-detail";
import { StatusIndicator } from "@monitor/components/status-indicator";
import type { Dashboard } from "@monitor/lib/dashboard-types";
import { DecisionFeedback } from "@monitor/views/dashboard/components/decision-card";
import { DisabledWorkflows } from "@monitor/views/dashboard/components/disabled-workflows";
import { GitHubItemTable } from "@monitor/views/dashboard/components/github-item-table";
import { GitHubWorkflowTable } from "@monitor/views/dashboard/components/github-workflow-table";
import { PrioritySections, type OverviewSection } from "@monitor/views/dashboard/components/priority-sections";
import { RepairStatus } from "@monitor/views/dashboard/components/repair-status";
import { SnapshotDecisions } from "@monitor/views/dashboard/components/snapshot-decisions";
import { useDecisionRequests } from "@monitor/views/dashboard/hooks/use-decision-requests";
import { dashboardDetailURL } from "@monitor/views/dashboard/lib/dashboard-detail-url";
import { decisionQueue, type DecisionQueue } from "@monitor/views/dashboard/lib/decision-queue";
import type { DecisionRequests } from "@monitor/views/dashboard/lib/decision-state";
import { disabledWorkflowRows } from "@monitor/views/dashboard/lib/workflow-enablement";
import "@monitor/views/dashboard/dashboard.css";

type DashboardPageProps = { dashboard: Dashboard | null; onChanged: () => void };

const overviewSections = (
  dashboard: Dashboard,
  queue: DecisionQueue,
  requests: DecisionRequests,
  cardID: string | null,
  operationHref: (id: string) => string,
): OverviewSection[] => {
  const repairs = queue.statusRepairs;
  const decisions = queue.actions.length + queue.retryOperations.length;
  const disabled = disabledWorkflowRows(dashboard, requests.submissions);
  const activity = [...dashboard.in_progress_runs, ...dashboard.requested_reruns];
  const repairLinks = new Map<string, string>();

  for (const item of dashboard.operations) {
    if (item.kind === "repair" && item.pull_request_url) {
      repairLinks.set(item.pull_request_url, operationHref(item.id));
    }
  }

  return [
    {
      id: "snapshot-actions-heading",
      title: "Pending decisions",
      count: decisions,
      countLabel: <StatusIndicator tone="warning" label={`${decisions} pending`} />,
      revealAction: cardID,
      content: <SnapshotDecisions queue={queue} dashboard={dashboard} requests={requests} expanded={cardID} />,
    },
    {
      id: "repair-status-heading",
      title: "Repair status",
      count: repairs.length,
      content: <RepairStatus repairs={repairs} operationHref={operationHref} />,
    },
    {
      id: "failures-heading",
      title: "Failed GitHub workflows",
      count: dashboard.failed_runs.length,
      content: <GitHubWorkflowTable dashboard={dashboard} runs={dashboard.failed_runs} variant="failed" />,
    },
    {
      id: "disabled-workflows-heading",
      title: "Disabled workflows",
      count: disabled.length,
      content: <DisabledWorkflows rows={disabled} />,
    },
    {
      id: "testing-issues-heading",
      title: "Testing issues",
      count: dashboard.testing_issues.length,
      content: (
        <GitHubItemTable
          items={dashboard.testing_issues}
          variant="testing-issue"
          commentTimes={dashboard.comment_recorded_at}
        />
      ),
    },
    {
      id: "running-github-heading",
      title: "GitHub workflow activity",
      count: activity.length,
      content: <GitHubWorkflowTable dashboard={dashboard} runs={activity} variant="activity" />,
    },
    {
      id: "pull-requests-heading",
      title: "Open pull requests",
      count: dashboard.pull_requests.length,
      content: (
        <GitHubItemTable
          items={dashboard.pull_requests}
          variant="pull-request"
          repairLinks={repairLinks}
          commentTimes={dashboard.comment_recorded_at}
        />
      ),
    },
  ];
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
  const historical = params.has("revision");
  const cardID = params.get("action");
  const selectedID = params.get("operation");
  const expanded = Boolean(selectedID && params.get("display") === "full");
  const requests = useDecisionRequests(dashboard, onChanged);
  const close = useCallback((): void => closeHistory(dashboardDetailURL(cardID)), [cardID]);
  const queue = decisionQueue(dashboard, requests.submissions, cardID);
  const { recorded } = queue;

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
        {!dashboard.mutations_enabled && !historical && (
          <p className="overview-actions-note control-help">Snapshot actions require a fresh, trusted snapshot.</p>
        )}
        {requests.error && (
          <div className="notification negative" role="alert">
            {requests.error.message}
          </div>
        )}
        {recorded && (
          <div className="overview-actions-note">
            <DecisionFeedback
              operations={dashboard.operations}
              publishedID={recorded.action.request_id}
              actionState={recorded.action.state}
            />
            {recorded.apply && (
              <AppLink className="app-link" followHref={openHistoryRow} href={operationHref(recorded.apply.id)}>
                View action result
              </AppLink>
            )}
          </div>
        )}
        <PrioritySections sections={overviewSections(dashboard, queue, requests, cardID, operationHref)} />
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
