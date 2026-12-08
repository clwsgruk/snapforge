import "./review-detail.css";
import { Icon, Modal } from "@canonical/react-ds-global";
import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";

import { AppLink, followDetail, returnToDetail } from "@monitor/app/router";
import "@monitor/components/history-detail.css";

const recordSources = {
  operation: { label: "Operations", icon: "status" },
  agent: { label: "Agent Runs", icon: "terminal" },
  audit: { label: "Audit log", icon: "clipboard-list" },
} as const;

type DetailHeaderProps = {
  kind: keyof typeof recordSources;
  status?: ReactNode;
  expanded: boolean;
  context: string;
  title: string;
  indexLabel: string;
  closeLabel: string;
  modeHref: string;
  onClose: () => void;
};

type HistoryDetailProps = DetailHeaderProps & {
  selectedID: string;
  returnRowID?: string;
  resultsID?: string;
  children: ReactNode;
};

// Native modality makes the page inert. Cycle the two tab boundaries as well so that
// moving beyond the last control keeps the keyboard in the panel.
const cycleTab = (event: KeyboardEvent): void => {
  if (event.key !== "Tab" || !(event.currentTarget instanceof HTMLDialogElement)) return;

  const controls = [
    ...event.currentTarget.querySelectorAll<HTMLElement>(
      "a[href], button:not(:disabled), summary, input:not(:disabled), textarea:not(:disabled), select:not(:disabled), [tabindex]",
    ),
  ].filter((control) => control.tabIndex >= 0 && control.checkVisibility());

  const first = controls.at(0);
  const last = controls.at(-1);
  const active = document.activeElement;
  const fromHeading = active?.matches("h2[tabindex], h3[tabindex]");

  if (event.shiftKey && (active === first || fromHeading)) {
    event.preventDefault();
    last?.focus();
  } else if (!event.shiftKey && active === last) {
    event.preventDefault();
    first?.focus();
  }
};

const useReturnFocus = (returnRowID?: string, resultsID?: string): void => {
  const [origin] = useState(() => ({
    opener: document.activeElement,
    rowID: returnRowID,
    resultsID,
    scrollTop: document.querySelector(".app-content")?.scrollTop,
  }));

  useEffect(
    () => (): void => {
      const row = origin.rowID && document.getElementById(`history-row-${origin.rowID}`);
      const fallback = origin.resultsID && document.getElementById(origin.resultsID);
      const opener = origin.opener;

      const target =
        opener instanceof HTMLElement && opener !== document.body && opener.isConnected ? opener : row || fallback;

      if (target) {
        const scrollport = target.closest(".app-content");

        if (scrollport && origin.scrollTop !== undefined) scrollport.scrollTop = origin.scrollTop;

        target.focus({ preventScroll: true });
      }
    },
    [origin],
  );
};

type DetailFocus = {
  heading: React.RefObject<HTMLHeadingElement | null>;
  dialog: React.RefObject<HTMLDialogElement | null>;
};

const useDetailFocus = (expanded: boolean, selectedID: string): DetailFocus => {
  const heading = useRef<HTMLHeadingElement>(null);
  const dialog = useRef<HTMLDialogElement>(null);

  useLayoutEffect(() => {
    const modal = dialog.current;

    if (!expanded && modal && !modal.open) modal.showModal();

    modal?.addEventListener("keydown", cycleTab);

    if (selectedID) heading.current?.focus({ preventScroll: true });

    return (): void => modal?.removeEventListener("keydown", cycleTab);
  }, [expanded, selectedID]);

  return { heading, dialog };
};

const DetailHeader = ({
  kind,
  status,
  expanded,
  context,
  title,
  indexLabel,
  closeLabel,
  modeHref,
  onClose,
  headingID,
  heading,
}: DetailHeaderProps & { headingID: string; heading: DetailFocus["heading"] }): React.JSX.Element => {
  const Heading = expanded ? "h2" : "h3";
  const modeLabel = expanded ? "Collapse to fly-out" : "Open full screen";
  const dismissLabel = expanded ? `Back to ${indexLabel}` : closeLabel;

  return (
    <header className="history-detail__header">
      <div className="history-detail__top">
        <span className="history-detail__source">
          <Icon icon={recordSources[kind].icon} />
          {recordSources[kind].label}
        </span>
        <div className="history-detail__actions">
          <AppLink
            followHref={expanded ? returnToDetail : followDetail}
            href={modeHref}
            aria-label={modeLabel}
            title={modeLabel}
          >
            <Icon icon={expanded ? "exit-fullscreen" : "fullscreen"} />
          </AppLink>
          <button type="button" aria-label={dismissLabel} title={dismissLabel} onClick={onClose}>
            <Icon icon="close" />
          </button>
        </div>
      </div>
      <div className="history-detail__title">
        <Heading id={headingID} ref={heading} tabIndex={-1}>
          {title}
        </Heading>
        {status}
      </div>
      {context && (
        <p className="history-detail__context">
          <Icon icon="repository" />
          {context}
        </p>
      )}
    </header>
  );
};

export const HistoryDetail = ({
  selectedID,
  returnRowID,
  resultsID,
  children,
  ...header
}: HistoryDetailProps): React.JSX.Element => {
  const { expanded, onClose } = header;
  const headingID = useId();
  // Keep the evidence subtree mounted when the modal becomes an inline region.
  const [body] = useState(() => document.createElement("div"));

  const attachBody = useCallback(
    (slot: HTMLDivElement | null): void => {
      slot?.append(body);
    },
    [body],
  );

  useReturnFocus(returnRowID, resultsID);

  const { heading, dialog } = useDetailFocus(expanded, selectedID);

  const content = (
    <>
      <DetailHeader {...header} headingID={headingID} heading={heading} />
      <div className="history-detail__body" ref={attachBody} />
    </>
  );

  return (
    <>
      {expanded ? (
        <section className="history-detail history-detail--expanded" aria-labelledby={headingID}>
          {content}
        </section>
      ) : (
        <Modal
          ref={dialog}
          className="history-detail history-detail--modal"
          aria-labelledby={headingID}
          aria-modal="true"
          closeOnBackdropClick
          onClose={onClose}
        >
          {content}
        </Modal>
      )}
      {createPortal(children, body)}
    </>
  );
};
