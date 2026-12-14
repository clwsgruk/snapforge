import { navigate } from "@monitor/app/router";
import type { Dashboard } from "@monitor/lib/dashboard-types";
import { PendingActionCard } from "@monitor/views/dashboard/components/pending-action-card";
import { RetryCard } from "@monitor/views/dashboard/components/retry-card";
import type { DecisionRequests } from "@monitor/views/dashboard/hooks/use-decision-requests";
import { dashboardDetailURL } from "@monitor/views/dashboard/lib/dashboard-detail-url";
import type { DecisionQueue } from "@monitor/views/dashboard/lib/decision-queue";

type SnapshotDecisionsProps = {
  queue: DecisionQueue;
  dashboard: Dashboard;
  requests: DecisionRequests;
  expanded: string | null;
};

export const SnapshotDecisions = ({
  dashboard,
  queue,
  requests,
  expanded,
}: SnapshotDecisionsProps): React.JSX.Element => {
  const toggle = (id: string): void => navigate(dashboardDetailURL(expanded === id ? null : id));
  const { actions, unresolved, retryOperations, pendingRetries } = queue;

  return (
    <div className="snapshot-action-list">
      {actions.map((action) => (
        <PendingActionCard
          key={action.id}
          action={action}
          dashboard={dashboard}
          requests={requests}
          expanded={expanded === action.id}
          onToggle={() => toggle(action.id)}
          child={unresolved.get(action.request_id)}
        />
      ))}
      {retryOperations.map((operation) => (
        <RetryCard
          key={operation.id}
          operation={operation}
          dashboard={dashboard}
          requests={requests}
          expanded={expanded === operation.id}
          onToggle={() => toggle(operation.id)}
          child={unresolved.get(pendingRetries.get(operation.id))}
        />
      ))}
    </div>
  );
};
