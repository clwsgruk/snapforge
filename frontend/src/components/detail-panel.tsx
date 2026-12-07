import { Icon } from "@canonical/react-ds-global";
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

export const DetailPanelClose = ({ onClick, label }: { onClick: () => void; label: string }): React.JSX.Element => (
  <button type="button" className="detail-panel-close" title={label} aria-label={label} onClick={onClick}>
    <Icon icon="close" />
  </button>
);
