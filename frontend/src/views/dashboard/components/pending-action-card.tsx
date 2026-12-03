import { useState } from "react";

import type { Dashboard, PendingSnapshotAction, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { DecisionCard } from "@monitor/views/dashboard/components/decision-card";
import { DecisionControls } from "@monitor/views/dashboard/components/decision-controls";
import { DecisionLinks } from "@monitor/views/dashboard/components/decision-links";
import { ExternalLink } from "@monitor/views/dashboard/components/external-link";
import { outcomeFor, type DecisionRequests } from "@monitor/views/dashboard/hooks/use-decision-requests";
import { pullRequestEffectURL } from "@monitor/views/dashboard/lib/operation-effect";

const decisionLabels = new Map([
  ["proposal-approval", "PR approval"],
  ["classification-review", "Triage"],
  ["enable-workflow", "Enable workflow"],
  ["rerun", "Rerun"],
  ["cancel", "Cancel run"],
  ["notify", "Notification"],
]);

const ProposalCommits = ({ action }: { action: PendingSnapshotAction }): React.JSX.Element | null => {
  if (!action.review) return null;

  return (
    <dl className="approval-evidence__details">
      <div>
        <dt>Upstream base</dt>
        <dd>
          <ExternalLink
            url={`https://github.com/${action.repository}/commit/${action.review.base_sha}`}
            label={action.review.base_sha.slice(0, 12)}
          />
        </dd>
      </div>
      <div>
        <dt>Proposed commit</dt>
        <dd>
          <ExternalLink
            url={`https://github.com/${action.review.staging_repository}/commit/${action.review.staging_commit_sha}`}
            label={action.review.staging_commit_sha.slice(0, 12)}
          />
        </dd>
      </div>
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
  const submission = requests.submissions[action.id];
  const requestID = submission?.requestID ?? action.request_id;
  const outcome = outcomeFor(dashboard.operations, requestID);
  const effectURL = outcome && pullRequestEffectURL(outcome);
  const proposal = action.kind === "proposal-approval";

  const awaitingLabel =
    action.state === "approved"
      ? `Approved · ${requestID}. Awaiting the apply outcome.`
      : `Submitted · ${submission?.action ?? "decision"} · ${requestID}. Awaiting the next snapshot.`;

  return (
    <DecisionCard
      id={action.id}
      repository={action.repository}
      title={action.title}
      label={decisionLabels.get(action.kind) ?? action.kind.replaceAll("-", " ")}
      expanded={expanded}
      onToggle={onToggle}
    >
      <p>{action.summary}</p>
      <small>Created {relativeTime(action.created_at)}</small>
      <ProposalCommits action={action} />
      <DecisionLinks dashboard={dashboard} action={action} requestID={requestID} />
      {proposal && (
        <label className="guidance-field">
          <span>Revision guidance</span>
          <textarea
            value={guidance}
            onChange={(event) => setGuidance(event.target.value)}
            maxLength={4000}
            placeholder="Explain what the next agent attempt should change…"
          />
        </label>
      )}
      <DecisionControls action={action} dashboard={dashboard} requests={requests} guidance={guidance} child={child} />
      {requestID && (
        <p className="control-help" role="status">
          {outcome
            ? `${outcome.label} · ${outcome.reason ?? outcome.outcome ?? "Outcome recorded"} · ${requestID}`
            : awaitingLabel}
        </p>
      )}
      {effectURL && <ExternalLink url={effectURL} label="Open the resulting pull request" />}
    </DecisionCard>
  );
};
