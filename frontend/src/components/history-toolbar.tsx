import { Button, Tabs } from "@canonical/react-ds-global";
import { createContext, useContext, useEffect, useId, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";

import { AppLink } from "@monitor/app/router";

import "./history-toolbar.css";

export const HistoryToolbarHost = createContext<HTMLDivElement | null>(null);

type HistoryToolbarProps = {
  label: string;
  tabs: { key: string; label: string; url: string }[];
  currentUrl: string;
  activeFilters: number;
  hidden: boolean;
  children: ReactNode;
};

export const HistoryToolbar = ({
  label,
  tabs,
  currentUrl,
  activeFilters,
  hidden,
  children,
}: HistoryToolbarProps): React.JSX.Element | null => {
  const host = useContext(HistoryToolbarHost);
  const [open, setOpen] = useState(false);
  const panelID = useId();
  const previousUrl = useRef(currentUrl);

  useEffect(() => {
    if (previousUrl.current !== currentUrl) {
      document.getElementById("dashboard-content")?.scrollTo({ top: 0 });
      previousUrl.current = currentUrl;
    }
  }, [currentUrl]);

  if (hidden) return null;

  const toolbar = (
    <div className="history-toolbar">
      <div className="history-toolbar__bar">
        <Tabs
          aria-label={label}
          listClassName="history-toolbar__tab-list"
          navigationRoot={{ key: label, label, items: tabs }}
          currentUrl={currentUrl}
          LinkComponent={AppLink}
        />
        <Button
          type="button"
          importance="secondary"
          aria-controls={panelID}
          aria-expanded={open}
          onClick={() => setOpen(!open)}
        >
          {activeFilters ? `Filters (${activeFilters})` : "Filters"}
        </Button>
      </div>
      <div className="history-toolbar__filters" role="group" aria-label="Filters" id={panelID} hidden={!open}>
        {children}
      </div>
    </div>
  );

  return host ? createPortal(toolbar, host) : toolbar;
};
