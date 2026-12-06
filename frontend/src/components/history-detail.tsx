import { useEffect, useId, useRef, type ReactNode } from "react";

import { AppLink } from "@monitor/app/router";
import { DetailPanelClose, DetailPanelHeader } from "@monitor/components/detail-panel";
import "@monitor/components/history-detail.css";

export const HistoryDetail = ({
  selectedID,
  expanded,
  context,
  title,
  indexLabel,
  closeLabel,
  modeHref,
  onClose,
  children,
}: {
  selectedID: string;
  expanded: boolean;
  context: string;
  title: string;
  indexLabel: string;
  closeLabel: string;
  modeHref: string;
  onClose: () => void;
  children: ReactNode;
}): React.JSX.Element => {
  const headingID = useId();
  const heading = useRef<HTMLHeadingElement>(null);

  useEffect(() => {
    const opener = document.activeElement;

    return (): void => {
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus({ preventScroll: true });
    };
  }, []);

  useEffect(() => {
    if (selectedID && (expanded || heading.current?.closest('[role="dialog"]'))) {
      heading.current?.focus({ preventScroll: true });
    }
  }, [expanded, selectedID]);

  useEffect(() => {
    const closeOnEscape = (event: KeyboardEvent): void => {
      if (!expanded && event.key === "Escape") onClose();
    };

    window.addEventListener("keydown", closeOnEscape);

    return (): void => window.removeEventListener("keydown", closeOnEscape);
  }, [expanded, onClose]);

  const Heading = expanded ? "h2" : "h3";

  return (
    <div className={`history-detail-layer${expanded ? " history-detail-layer--expanded" : ""}`}>
      <section
        aria-labelledby={headingID}
        className={`detail-panel history-detail${expanded ? " history-detail--expanded" : ""}`}
        role={expanded ? "region" : "dialog"}
      >
        <DetailPanelHeader className="history-detail__header">
          <div>
            <span className="eyebrow">{context}</span>
            <Heading id={headingID} ref={heading} tabIndex={-1}>
              {title}
            </Heading>
          </div>
          <div className="history-detail__actions">
            <AppLink className="detail-mode-link" href={modeHref}>
              {expanded ? "Collapse to fly-out" : "Open full screen"}
            </AppLink>
            <DetailPanelClose label={expanded ? `Back to ${indexLabel}` : closeLabel} onClick={onClose}>
              {expanded ? `Back to ${indexLabel}` : undefined}
            </DetailPanelClose>
          </div>
        </DetailPanelHeader>
        <div className="detail-panel__body history-detail__body">{children}</div>
      </section>
    </div>
  );
};
