import { Button } from "@canonical/react-ds-global";

import type { Dashboard, PendingSnapshotAction } from "@monitor/lib/dashboard-types";
import { controlFor, outcomeFor, type DecisionRequests } from "@monitor/views/dashboard/hooks/use-decision-requests";

export const EnableWorkflowButton = ({
  action,
  dashboard,
  requests,
}: {
  action: PendingSnapshotAction;
  dashboard: Dashboard;
  requests: DecisionRequests;
}): React.JSX.Element => {
  const control = controlFor(dashboard.allowed_controls, "enable-workflow", action.id, action.binding_hash);
  const submitted = requests.submissions[action.id];
  const waiting = submitted && !outcomeFor(dashboard.operations, submitted.requestID);

  return (
    <Button
      importance="secondary"
      disabled={
        !dashboard.mutations_enabled ||
        !dashboard.csrf_token ||
        action.state !== "pending" ||
        !control?.enabled ||
        requests.busy.has(action.id) ||
        waiting
      }
      title={
        control?.reason ??
        (!control?.enabled ? "The current snapshot has no re-enable control for this workflow." : undefined)
      }
      onClick={() => void requests.send("enable-workflow", action.id, action.binding_hash)}
    >
      Re-enable workflow
    </Button>
  );
};
