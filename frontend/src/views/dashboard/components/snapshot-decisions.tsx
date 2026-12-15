import { navigate } from "@monitor/app/router";
import type { Dashboard } from "@monitor/lib/dashboard-types";
import { PendingActionCard } from "@monitor/views/dashboard/components/pending-action-card";
import { RetryCard } from "@monitor/views/dashboard/components/retry-card";
import { dashboardDetailURL } from "@monitor/views/dashboard/lib/dashboard-detail-url";
import type { DecisionQueue } from "@monitor/views/dashboard/lib/decision-queue";
import type { DecisionRequests } from "@monitor/views/dashboard/lib/decision-state";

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

  return (
    <div className="snapshot-action-list">
      {queue.actions.map((row) => (
        <PendingActionCard
          key={row.action.id}
          row={row}
          dashboard={dashboard}
          requests={requests}
          expanded={expanded === row.action.id}
          onToggle={() => toggle(row.action.id)}
        />
      ))}
      {queue.retryOperations.map((row) => (
        <RetryCard
          key={row.operation.id}
          row={row}
          dashboard={dashboard}
          requests={requests}
          expanded={expanded === row.operation.id}
          onToggle={() => toggle(row.operation.id)}
        />
      ))}
    </div>
  );
};
