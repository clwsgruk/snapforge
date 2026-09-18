import type { ReactNode } from "react";

import "@monitor/components/detail-panel.css";

// Native dialog/section roots use detail-panel and detail-panel__body so modal
// behavior and route expansion remain with the owning feature.
export const DetailPanelHeader = ({
  children,
  className = "",
}: {
  children: ReactNode;
  className?: string;
}): React.JSX.Element => <header className={`detail-panel__header ${className}`}>{children}</header>;

export const DetailPanelClose = ({
  onClick,
  label,
  children,
}: {
  onClick: () => void;
  label: string;
  children?: ReactNode;
}): React.JSX.Element => (
  <button
    type="button"
    className={`detail-panel-close${children ? " detail-panel-close--labelled" : ""}`}
    aria-label={label}
    onClick={onClick}
  >
    {children ?? "×"}
  </button>
);
