import { Button } from "@canonical/react-ds-global";

import { AppLink, openHistoryRow } from "@monitor/app/router";
import type { Dashboard, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { DecisionCard } from "@monitor/views/dashboard/components/decision-card";
import { controlFor, outcomeFor, type DecisionRequests } from "@monitor/views/dashboard/hooks/use-decision-requests";
import { dashboardDetailURL } from "@monitor/views/dashboard/lib/dashboard-detail-url";
import { latestActionsRunURL } from "@monitor/views/workflows/lib/operation-graph";
import { operationLabel, operationReason } from "@monitor/views/workflows/lib/operation-presentation";
import { OperationLink } from "@monitor/views/workflows/operation-link";

type RetryCardProps = {
  dashboard: Dashboard;
  requests: DecisionRequests;
  operation: SnapshotOperation;
  pendingRequest?: string;
  expanded: boolean;
  onToggle: () => void;
};

export const RetryCard = ({
  dashboard,
  requests,
  operation,
  pendingRequest,
  expanded,
  onToggle,
}: RetryCardProps): React.JSX.Element => {
  const { submissions, busy, send } = requests;
  const submission = submissions[operation.id];
  const outcome = outcomeFor(dashboard.operations, submission?.requestID);
  const canSubmit = Boolean(dashboard.mutations_enabled && dashboard.csrf_token && !busy.has(operation.id));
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
          {runURL && <OperationLink url={runURL}>Open repair workflow run</OperationLink>}
        </div>
        <div className="repair-retry__actions">
          <Button
            importance="secondary"
            disabled={!canSubmit || !control?.enabled || Boolean(submission)}
            onClick={() => void send("retry", operation.id, "")}
          >
            Retry repair
          </Button>
          {dismiss?.enabled && (
            <Button
              importance="secondary"
              disabled={!canSubmit || Boolean(submission)}
              onClick={() => void send("dismiss", operation.id, "")}
            >
              Dismiss
            </Button>
          )}
          {pendingRequest && (
            <Button
              importance="secondary"
              disabled={!canSubmit}
              onClick={() => void send("retry", operation.id, "", { resume: pendingRequest })}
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
        {submission && (
          <p className="control-help" role="status">
            {outcome
              ? `${outcome.label} · ${operationReason(outcome) ?? outcome.outcome ?? "Outcome recorded"} · ${outcome.request_id}`
              : `Submitted · ${submission.action} · ${submission.requestID}`}
          </p>
        )}
      </div>
    </DecisionCard>
  );
};
