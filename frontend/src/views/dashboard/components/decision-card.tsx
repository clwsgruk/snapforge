import type { ReactNode } from "react";

import { StatusIndicator } from "@monitor/components/status-indicator";
import type { PendingSnapshotAction } from "@monitor/lib/dashboard-types";
import { repositoryName } from "@monitor/lib/repository";
import type { DecisionRequestState } from "@monitor/views/dashboard/hooks/use-decision-requests";
import { operationReason } from "@monitor/views/workflows/lib/operation-presentation";

type DecisionCardProps = {
  id: string;
  title: string;
  repository?: string;
  label: string;
  expanded: boolean;
  onToggle: () => void;
  children: ReactNode;
};

export const DecisionCard = ({
  id,
  title,
  repository,
  label,
  expanded,
  onToggle,
  children,
}: DecisionCardProps): React.JSX.Element => {
  const detailsID = `action-details-${encodeURIComponent(id)}`;

  return (
    <article className="action-card" id={`action-${encodeURIComponent(id)}`}>
      <h3>
        <button
          type="button"
          aria-expanded={expanded}
          aria-controls={detailsID}
          className="action-card__header"
          onClick={onToggle}
        >
          <span className="action-card__identity">
            {repository && <span className="eyebrow">{repositoryName(repository)}</span>}
            <span>{title}</span>
          </span>
          <span className="action-card__header-end">
            <StatusIndicator tone={label === "PR approval" ? "information" : "warning"} label={label} />
            <span aria-hidden="true" className="action-card__indicator">
              {expanded ? "Hide" : "Show"}
            </span>
          </span>
        </button>
      </h3>
      <div className="action-card__body" id={detailsID} hidden={!expanded}>
        {expanded && children}
      </div>
    </article>
  );
};

export const DecisionFeedback = ({
  request: { requestID, submission, outcome },
  actionState,
}: {
  request: DecisionRequestState;
  actionState?: PendingSnapshotAction["state"];
}): React.JSX.Element | null => {
  if (!requestID) return null;

  let message = `Submitted · ${submission?.action ?? "decision"} · ${requestID}`;

  if (actionState === "revision-requested" && outcome?.outcome === "revision-requested")
    message = `Revision requested · ${requestID}`;
  else if (outcome)
    message = `${outcome.label} · ${operationReason(outcome) ?? outcome.outcome ?? "Outcome recorded"} · ${requestID}`;
  else if (actionState === "approved") message = `Approved · ${requestID}. Awaiting the apply outcome.`;
  else if (actionState) message += ". Awaiting the next snapshot.";

  return (
    <p className="control-help" role="status">
      {message}
    </p>
  );
};
