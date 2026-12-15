import type { ReactNode } from "react";

import { StatusIndicator } from "@monitor/components/status-indicator";
import type { PendingSnapshotAction, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { repositoryName } from "@monitor/lib/repository";
import { outcomeFor, type Submission } from "@monitor/views/dashboard/lib/decision-state";
import { operationReason } from "@monitor/views/workflows/lib/operation-presentation";

type DecisionCardProps = {
  id: string;
  title: string;
  repository?: string;
  label: string;
  tone: "information" | "warning";
  expanded: boolean;
  onToggle: () => void;
  children: ReactNode;
};

export const DecisionCard = ({
  id,
  title,
  repository,
  label,
  tone,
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
            <StatusIndicator tone={tone} label={label} />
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
  operations,
  submission,
  publishedID,
  actionState,
}: {
  operations: SnapshotOperation[];
  submission?: Submission;
  publishedID?: string;
  actionState?: PendingSnapshotAction["state"];
}): React.JSX.Element | null => {
  const requestID = submission?.requestID ?? publishedID;

  if (!requestID) return null;

  const outcome = outcomeFor(operations, requestID);

  let message = `Submitted · ${submission?.action ?? "decision"} · ${requestID}`;

  if (actionState === "revision-requested" && outcome?.outcome === "revision-requested")
    message = `Revision requested · ${requestID}`;
  else if (outcome)
    message = `${outcome.label} · ${operationReason(outcome) ?? outcome.outcome ?? "Outcome recorded"} · ${requestID}`;
  else if (actionState === "approved") message = `Approved · ${requestID}. Awaiting the apply outcome.`;
  else if (actionState && actionState !== "pending" && actionState !== "submitted")
    message = `Decision ${actionState.replaceAll("-", " ")} · ${requestID}`;
  else if (actionState) message += ". Awaiting the next snapshot.";

  return (
    <p className="control-help" role="status">
      {message}
    </p>
  );
};
