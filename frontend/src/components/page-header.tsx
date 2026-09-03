import { Button } from "@canonical/react-ds-global";

import { clockTime, countdown } from "@monitor/lib/format";

type PageHeaderProps = {
  title: string;
  summary: string;
  refreshing: boolean;
  lastRefreshedAt: number | null;
  nextRefreshAt: number | null;
  now: number;
  refresh: () => void;
};

export const PageHeader = ({
  title,
  summary,
  refreshing,
  lastRefreshedAt,
  nextRefreshAt,
  now,
  refresh,
}: PageHeaderProps): React.JSX.Element => (
  <header className="app-header">
    <div className="app-header__title">
      <h1>{title}</h1>
      <span className="app-header__summary">{summary}</span>
    </div>
    <div className="refresh-controls">
      <div className="refresh-timing" aria-live="polite">
        <span>
          Last refresh <strong>{clockTime(lastRefreshedAt)}</strong>
        </span>
        <span>
          Next refresh in <strong className="tabular">{countdown(nextRefreshAt, now)}</strong>
        </span>
      </div>
      <Button
        importance="secondary"
        aria-disabled={refreshing}
        aria-label={refreshing ? "Refreshing dashboard" : "Refresh dashboard"}
        disabled={refreshing}
        onClick={refresh}
      >
        {refreshing ? "Refreshing…" : "Refresh"}
      </Button>
    </div>
    {refreshing && (
      <div
        aria-label="Refreshing dashboard data"
        aria-valuetext="Refreshing"
        className="refresh-progress"
        role="progressbar"
      >
        <span />
      </div>
    )}
  </header>
);
