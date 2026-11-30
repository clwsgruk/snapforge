import type { ReactNode } from "react";

import { operationExternalURL } from "@monitor/views/workflows/lib/operation-graph";

export const OperationLink = ({
  url,
  children,
  className = "app-link",
  unavailable = "(unavailable)",
}: {
  url: string | undefined;
  children: ReactNode;
  className?: string;
  unavailable?: ReactNode;
}): React.JSX.Element => {
  const safeURL = operationExternalURL(url);

  if (!safeURL)
    return (
      <span>
        {children} <small>{unavailable}</small>
      </span>
    );

  return (
    <a className={className} href={safeURL} target="_blank" rel="noopener noreferrer">
      {children}
      <span className="monitor-visually-hidden"> (opens in a new tab)</span>
    </a>
  );
};
