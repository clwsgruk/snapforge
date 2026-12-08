import type { ReactNode } from "react";

import { githubURL } from "@monitor/lib/github-url";

const newTabNotice = "(opens in a new tab)";

export const GitHubLink = ({
  url,
  children,
  className = "app-link",
  "aria-label": label,
  unavailable = "(unavailable)",
}: {
  url?: string;
  children: ReactNode;
  className?: string;
  "aria-label"?: string;
  unavailable?: string | null;
}): React.JSX.Element => {
  const href = githubURL(url);

  if (!href)
    return (
      <span>
        {children}
        {unavailable && <small> {unavailable}</small>}
      </span>
    );

  return (
    <a
      className={className}
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      aria-label={label && `${label} ${newTabNotice}`}
    >
      {children}
      {!label && <span className="monitor-visually-hidden"> {newTabNotice}</span>}
    </a>
  );
};
