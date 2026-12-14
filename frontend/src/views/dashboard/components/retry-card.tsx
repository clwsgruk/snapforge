import { Button } from "@canonical/react-ds-global";

import { AppLink, openHistoryRow } from "@monitor/app/router";
import { GitHubLink } from "@monitor/components/github-link";
import type { Dashboard, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { DecisionCard, DecisionFeedback } from "@monitor/views/dashboard/components/decision-card";
import { PendingRepairLinks } from "@monitor/views/dashboard/components/decision-links";
import {
  controlFor,
  decisionRequestState,
  type DecisionRequests,
} from "@monitor/views/dashboard/hooks/use-decision-requests";
import { dashboardDetailURL } from "@monitor/views/dashboard/lib/dashboard-detail-url";
import { latestActionsRunURL } from "@monitor/views/workflows/lib/operation-graph";
import { operationLabel, operationReason } from "@monitor/views/workflows/lib/operation-presentation";

type RetryCardProps = {
  dashboard: Dashboard;
  requests: DecisionRequests;
  operation: SnapshotOperation;
  child?: SnapshotOperation;
  expanded: boolean;
  onToggle: () => void;
};

export const RetryCard = ({
  dashboard,
  requests,
  operation,
  child,
  expanded,
  onToggle,
}: RetryCardProps): React.JSX.Element => {
  const { send } = requests;
  const request = decisionRequestState(dashboard, requests, operation.id);
  const canDecide = request.canSend && !request.submission;
  const control = controlFor(dashboard.allowed_controls, "retry", operation.id);
  const dismiss = controlFor(dashboard.allowed_controls, "dismiss", operation.id);
  const reason = operationReason(operation);
  const runURL = latestActionsRunURL(operation);
  const limit = operation.budget?.max_iterations;

  return (
    <DecisionCard
      id={operation.id}
      repository={operation.subject?.repository}
      title={operationLabel(operation)}
      label="Repair retry"
      expanded={expanded}
      onToggle={onToggle}
    >
      <div className="repair-retry">
        {reason && <p>{reason}</p>}
        <div className="repair-retry__links">
          <AppLink
            className="app-link"
            followHref={openHistoryRow}
            href={dashboardDetailURL(operation.id, operation.id)}
          >
            View repair details
          </AppLink>
          {runURL && <GitHubLink url={runURL}>Open repair workflow run</GitHubLink>}
        </div>
        {child && <PendingRepairLinks child={child} cardID={operation.id} />}
        <div className="repair-retry__actions">
          <Button
            importance="secondary"
            disabled={!canDecide || !control?.enabled}
            onClick={() => void send("retry", operation.id, "")}
          >
            Retry repair
          </Button>
          {dismiss?.enabled && (
            <Button importance="secondary" disabled={!canDecide} onClick={() => void send("dismiss", operation.id, "")}>
              Dismiss
            </Button>
          )}
          {child?.request_id && (
            <Button
              importance="secondary"
              disabled={!request.canSend}
              onClick={() => void send("retry", operation.id, "", { resume: child.request_id })}
            >
              Resume repair dispatch
            </Button>
          )}
          <span className="control-help">
            {limit
              ? `A retry starts a new repair with up to ${limit} ${limit === 1 ? "attempt" : "attempts"}.`
              : "A retry starts a new repair with a fresh attempt budget."}
          </span>
          {dismiss?.enabled && (
            <span className="control-help">
              Dismiss stops automatic repairs for this workflow failure on this commit.
            </span>
          )}
        </div>
        <DecisionFeedback request={request} />
      </div>
    </DecisionCard>
  );
};
