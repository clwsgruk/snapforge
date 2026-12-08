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
    <details
      className="review-card"
      onToggle={(event) => {
        if (event.currentTarget.open) setVisited(true);
      }}
    >
      <summary>
        <span>
          <strong>{title}</strong>
          {context && <small>{context}</small>}
        </span>
        {meta && <span>{meta}</span>}
      </summary>
      {visited && <div className="review-card__body">{children}</div>}
    </details>
  );
}
