import type { ReactNode } from "react";

import { StatusIndicator } from "@monitor/components/status-indicator";
import { repositoryName } from "@monitor/lib/repository";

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
