import { Button } from "@canonical/react-ds-global";

import type { Dashboard, PendingSnapshotAction, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { EnableWorkflowButton } from "@monitor/views/dashboard/components/enable-workflow-button";
import { controlFor, outcomeFor, type DecisionRequests } from "@monitor/views/dashboard/hooks/use-decision-requests";

const effectControls = [
  { action: "rerun", label: "Rerun failed jobs once" },
  { action: "cancel", label: "Cancel workflow run" },
  { action: "notify", label: "Post FYI comment" },
] as const;

type ControlProps = {
  action: PendingSnapshotAction;
  dashboard: Dashboard;
  requests: DecisionRequests;
  guidance: string;
};

const ProposalButtons = ({
  action,
  dashboard,
  requests,
  guidance,
  canMutate,
}: ControlProps & { canMutate: boolean }): React.JSX.Element => {
  const controls = dashboard.allowed_controls;
  const { send } = requests;
  const approve = controlFor(controls, "approve", action.id, action.binding_hash);
  const reject = controlFor(controls, "reject", action.id, action.binding_hash);
  const revise = controlFor(controls, "revise", action.id, action.binding_hash);

  return (
    <>
      <Button
        importance="primary"
        anticipation="constructive"
        disabled={!canMutate || !approve?.enabled || !action.review}
        onClick={() => void send("approve", action.id, action.binding_hash)}
      >
        Approve and open PR
      </Button>

      <Button
        importance="secondary"
        disabled={!canMutate || !revise?.enabled || !guidance.trim()}
        onClick={() => void send("revise", action.id, action.binding_hash, { guidance })}
      >
        Request agent revision
      </Button>

      <Button
        importance="tertiary"
        anticipation="destructive"
        disabled={!canMutate || !reject?.enabled}
        onClick={() => void send("reject", action.id, action.binding_hash)}
      >
        Decline proposal
      </Button>
    </>
  );
};

export const DecisionControls = ({
  action,
  dashboard,
  requests,
  guidance,
  child,
}: ControlProps & { child?: SnapshotOperation }): React.JSX.Element => {
  const { busy, submissions, send } = requests;
  const controls = dashboard.allowed_controls;
  const submission = submissions[action.id];
  const outcome = outcomeFor(dashboard.operations, submission?.requestID);
  const resumeAction = child?.kind === "apply" ? child.intent?.action : "revise";
  const proposal = action.kind === "proposal-approval";

  const canMutate = Boolean(
    dashboard.mutations_enabled &&
    dashboard.csrf_token &&
    action.state === "pending" &&
    (!submission || outcome) &&
    !busy.has(action.id),
  );

  return (
    <div className="action-card__controls">
      {child &&
        action.request_id &&
        resumeAction &&
        (child.kind !== "apply" || child.id === `op-apply-${action.request_id}`) && (
          <Button
            importance="secondary"
            disabled={
              !dashboard.mutations_enabled ||
              !dashboard.csrf_token ||
              busy.has(action.id) ||
              (resumeAction === "revise" && !guidance.trim())
            }
            onClick={() =>
              void send(resumeAction, action.id, action.binding_hash, {
                resume: action.request_id,
                guidance,
              })
            }
          >
            {child.kind === "apply" ? "Check GitHub for the effect" : "Resume repair dispatch"}
          </Button>
        )}
      {action.kind === "enable-workflow" && (
        <EnableWorkflowButton action={action} dashboard={dashboard} requests={requests} />
      )}
      {!proposal &&
        effectControls.map(({ action: verb, label }) => {
          const control = controlFor(controls, verb, action.id, action.binding_hash);

          return control ? (
            <Button
              key={verb}
              importance="secondary"
              disabled={!canMutate || !control.enabled}
              onClick={() => void send(verb, action.id, action.binding_hash)}
            >
              {label}
            </Button>
          ) : null;
        })}
      {proposal && (
        <ProposalButtons
          action={action}
          dashboard={dashboard}
          requests={requests}
          guidance={guidance}
          canMutate={canMutate}
        />
      )}
    </div>
  );
};
