import { useState } from "react";

import { GitHubLink } from "@monitor/components/github-link";
import { ReceiptEffectLink } from "@monitor/components/receipt-effect-link";
import type { Dashboard, PendingSnapshotAction, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { DecisionCard, DecisionFeedback } from "@monitor/views/dashboard/components/decision-card";
import { DecisionControls } from "@monitor/views/dashboard/components/decision-controls";
import { DecisionLinks } from "@monitor/views/dashboard/components/decision-links";
import type { ActionRow } from "@monitor/views/dashboard/lib/decision-queue";
import { decisionToken, type DecisionRequests } from "@monitor/views/dashboard/lib/decision-state";
import { proposalStagingReceipt } from "@monitor/views/dashboard/lib/operation-effect";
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
  row,
  dashboard,
  requests,
  expanded,
  onToggle,
}: {
  row: ActionRow;
  dashboard: Dashboard;
  requests: DecisionRequests;
  expanded: boolean;
  onToggle: () => void;
}): React.JSX.Element => {
  const { action, parent, child } = row;
  const [guidance, setGuidance] = useState("");
  const canSend = Boolean(decisionToken(dashboard, requests.busy, action.id));
  const submission = requests.submissions.get(action.id);
  const proposal = action.kind === "proposal-approval";
  const revising = child?.kind === "repair";
  const canDecide = canSend && action.state === "pending" && !submission && !child;

  return (
    <DecisionCard
      id={action.id}
      repository={action.repository}
      title={revising ? "Repair revision" : action.title}
      tone={proposal && !revising ? "information" : "warning"}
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
      <DecisionLinks {...row} />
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
      <DecisionFeedback
        operations={dashboard.operations}
        submission={submission}
        publishedID={action.request_id}
        actionState={action.state}
      />
    </DecisionCard>
  );
};
