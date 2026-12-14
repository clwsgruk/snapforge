import { useState } from "react";

import { GitHubLink } from "@monitor/components/github-link";
import { ReceiptEffectLink } from "@monitor/components/receipt-effect-link";
import type { Dashboard, PendingSnapshotAction, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { DecisionCard, DecisionFeedback } from "@monitor/views/dashboard/components/decision-card";
import { DecisionControls } from "@monitor/views/dashboard/components/decision-controls";
import { DecisionLinks } from "@monitor/views/dashboard/components/decision-links";
import { decisionRequestState, type DecisionRequests } from "@monitor/views/dashboard/hooks/use-decision-requests";
import { proposalStagingReceipt, pullRequestEffectURL } from "@monitor/views/dashboard/lib/operation-effect";
import { operationLabel } from "@monitor/views/workflows/lib/operation-presentation";

const decisionLabels = new Map([
  ["proposal-approval", "PR approval"],
  ["classification-review", "Triage"],
  ["enable-workflow", "Enable workflow"],
  ["rerun", "Rerun"],
  ["cancel", "Cancel run"],
  ["notify", "Notification"],
]);

const ProposalCommits = ({
  action,
  parent,
}: {
  action: PendingSnapshotAction;
  parent?: SnapshotOperation;
}): React.JSX.Element | null => {
  if (!action.review) return null;

  const comparison = proposalStagingReceipt(action, parent);

  return (
    <dl className="approval-evidence__details">
      <div>
        <dt>Upstream base</dt>
        <dd>
          <GitHubLink url={`https://github.com/${action.repository}/commit/${action.review.base_sha}`}>
            {action.review.base_sha.slice(0, 12)}
          </GitHubLink>
        </dd>
      </div>
      <div>
        <dt>Proposed commit</dt>
        <dd>
          <GitHubLink
            url={`https://github.com/${action.review.staging_repository}/commit/${action.review.staging_commit_sha}`}
          >
            {action.review.staging_commit_sha.slice(0, 12)}
          </GitHubLink>
        </dd>
      </div>
      {comparison && (
        <div>
          <dt className="monitor-visually-hidden">Comparison</dt>
          <dd>
            <ReceiptEffectLink receipt={comparison} />
          </dd>
        </div>
      )}
    </dl>
  );
};

export const PendingActionCard = ({
  action,
  dashboard,
  requests,
  expanded,
  onToggle,
  child,
}: {
  action: PendingSnapshotAction;
  dashboard: Dashboard;
  requests: DecisionRequests;
  expanded: boolean;
  onToggle: () => void;
  child?: SnapshotOperation;
}): React.JSX.Element => {
  const [guidance, setGuidance] = useState("");
  const request = decisionRequestState(dashboard, requests, action.id, action.request_id);
  const { requestID, outcome, canSend, submission } = request;
  const effectURL = outcome && pullRequestEffectURL(outcome);
  const proposal = action.kind === "proposal-approval";
  const parent = dashboard.operations.find((item) => item.id === action.operation_id);
  const revising = child?.kind === "repair";
  const canDecide = canSend && action.state === "pending" && (!submission || Boolean(outcome));

  return (
    <DecisionCard
      id={action.id}
      repository={action.repository}
      title={revising ? "Repair revision" : action.title}
      label={revising ? "Pending" : (decisionLabels.get(action.kind) ?? action.kind.replaceAll("-", " "))}
      expanded={expanded}
      onToggle={onToggle}
    >
      <div className="action-card__summary">
        <p>{action.summary}</p>
        <small>Created {relativeTime(action.created_at)}</small>
        {proposal && parent?.kind === "repair" && <small>{operationLabel(parent)}</small>}
      </div>
      <ProposalCommits action={action} parent={parent} />
      <DecisionLinks parent={parent} dashboard={dashboard} action={action} requestID={requestID} child={child} />
      {proposal && (
        <label className="guidance-field">
          <span>Revision guidance</span>
          {revising && <small>To resume dispatch, enter the same guidance you sent with this request.</small>}
          <textarea
            aria-label="Revision guidance"
            value={guidance}
            onChange={(event) => setGuidance(event.target.value)}
            maxLength={4000}
            placeholder={
              revising ? "Enter the original revision guidance…" : "Explain what the next agent attempt should change…"
            }
          />
        </label>
      )}
      <DecisionControls
        action={action}
        controls={dashboard.allowed_controls}
        send={requests.send}
        canDecide={canDecide}
        canSend={canSend}
        guidance={guidance}
        child={child}
      />
      <DecisionFeedback request={request} actionState={action.state} />
      {effectURL && <GitHubLink url={effectURL}>Open the resulting pull request</GitHubLink>}
    </DecisionCard>
  );
};
