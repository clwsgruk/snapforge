import { Button } from "@canonical/react-ds-global";

import { AppLink, openHistoryRow } from "@monitor/app/router";
import { GitHubLink } from "@monitor/components/github-link";
import type { Dashboard } from "@monitor/lib/dashboard-types";
import { DecisionCard, DecisionFeedback } from "@monitor/views/dashboard/components/decision-card";
import { PendingRepairLinks } from "@monitor/views/dashboard/components/decision-links";
import { dashboardDetailURL } from "@monitor/views/dashboard/lib/dashboard-detail-url";
import type { RetryRow } from "@monitor/views/dashboard/lib/decision-queue";
import { decisionToken, type DecisionRequests } from "@monitor/views/dashboard/lib/decision-state";
import { latestActionsRunURL } from "@monitor/views/workflows/lib/operation-graph";
import { operationLabel, operationReason } from "@monitor/views/workflows/lib/operation-presentation";

type RetryCardProps = {
  row: RetryRow;
  dashboard: Dashboard;
  requests: DecisionRequests;
  expanded: boolean;
  onToggle: () => void;
};

export const RetryCard = ({ dashboard, requests, row, expanded, onToggle }: RetryCardProps): React.JSX.Element => {
  const { operation, child, retry, dismiss } = row;
  const { send } = requests;
  const canSend = Boolean(decisionToken(dashboard, requests.busy, operation.id));
  const submission = requests.submissions.get(operation.id);
  const canDecide = canSend && !submission && !child;
  const reason = operationReason(operation);
  const runURL = latestActionsRunURL(operation);
  const limit = operation.budget?.max_iterations;

  return (
    <DecisionCard
      id={operation.id}
      repository={operation.subject?.repository}
      title={operationLabel(operation)}
      label="Repair retry"
      tone="warning"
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
            disabled={!canDecide || !retry?.enabled}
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
              disabled={!canSend}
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
        <DecisionFeedback operations={dashboard.operations} submission={submission} publishedID={child?.request_id} />
      </div>
    </DecisionCard>
  );
};
