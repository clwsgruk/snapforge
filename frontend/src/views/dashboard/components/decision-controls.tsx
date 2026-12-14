import { Button } from "@canonical/react-ds-global";

import type { PendingSnapshotAction, SnapshotControl, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { controlFor, type DecisionRequests } from "@monitor/views/dashboard/hooks/use-decision-requests";

const effectControls = [
  { action: "rerun", label: "Rerun failed jobs once" },
  { action: "notify", label: "Post FYI comment" },
] as const;

type ControlProps = {
  action: PendingSnapshotAction;
  controls: SnapshotControl[];
  send: DecisionRequests["send"];
  canDecide: boolean;
  guidance: string;
};

const ProposalButtons = ({ action, controls, send, canDecide, guidance }: ControlProps): React.JSX.Element => {
  const approve = controlFor(controls, "approve", action.id, action.binding_hash);
  const reject = controlFor(controls, "reject", action.id, action.binding_hash);
  const revise = controlFor(controls, "revise", action.id, action.binding_hash);

  return (
    <>
      <Button
        importance="primary"
        anticipation="constructive"
        disabled={!canDecide || !approve?.enabled || !action.review}
        onClick={() => void send("approve", action.id, action.binding_hash)}
      >
        Approve and open PR
      </Button>

      <Button
        importance="secondary"
        disabled={!canDecide || !revise?.enabled || !guidance.trim()}
        onClick={() => void send("revise", action.id, action.binding_hash, { guidance })}
      >
        Request agent revision
      </Button>

      <Button
        importance="tertiary"
        anticipation="destructive"
        disabled={!canDecide || !reject?.enabled}
        onClick={() => void send("reject", action.id, action.binding_hash)}
      >
        Decline proposal
      </Button>
    </>
  );
};

export const DecisionControls = ({
  action,
  controls,
  send,
  canDecide,
  guidance,
  child,
  canSend,
}: ControlProps & { child?: SnapshotOperation; canSend: boolean }): React.JSX.Element => {
  const resumeAction = child?.kind === "apply" ? child.intent?.action : "revise";
  const proposal = action.kind === "proposal-approval";

  const enable = controlFor(controls, "enable-workflow", action.id, action.binding_hash);

  return (
    <div className="action-card__controls">
      {child && action.request_id && resumeAction && (
        <Button
          importance="secondary"
          disabled={!canSend || (resumeAction === "revise" && !guidance.trim())}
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
        <Button
          importance="secondary"
          disabled={!canDecide || !enable?.enabled}
          title={
            enable?.reason ??
            (!enable?.enabled ? "The current snapshot has no re-enable control for this workflow." : undefined)
          }
          onClick={() => void send("enable-workflow", action.id, action.binding_hash)}
        >
          Re-enable workflow
        </Button>
      )}
      {!proposal &&
        effectControls.map(({ action: verb, label }) => {
          const control = controlFor(controls, verb, action.id, action.binding_hash);

          return control ? (
            <Button
              key={verb}
              importance="secondary"
              disabled={!canDecide || !control.enabled}
              onClick={() => void send(verb, action.id, action.binding_hash)}
            >
              {label}
            </Button>
          ) : null;
        })}
      {proposal && child?.kind !== "repair" && (
        <ProposalButtons action={action} controls={controls} send={send} guidance={guidance} canDecide={canDecide} />
      )}
    </div>
  );
};
