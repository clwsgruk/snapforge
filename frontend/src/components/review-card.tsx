import "./review-card.css";
import { Accordion } from "@canonical/react-ds-global";
import { useState, type ReactNode } from "react";

export function ReviewCard({
  title,
  context,
  meta,
  children,
}: {
  title: string;
  context?: string;
  meta?: string;
  children: ReactNode;
}): React.JSX.Element {
  const [visited, setVisited] = useState(false);

  return (
    <Accordion.Item
      className="review-card"
      onExpandedChange={(open) => {
        if (open) setVisited(true);
      }}
      heading={
        <span className="review-card__heading">
          <span>
            <strong>{title}</strong>
            {context && <small>{context}</small>}
          </span>
          {meta && <span className="review-card__meta">{meta}</span>}
        </span>
      }
    >
      {visited && <div className="review-card__body">{children}</div>}
    </Accordion.Item>
  );
}
