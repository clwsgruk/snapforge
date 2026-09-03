import { Button } from "@canonical/react-ds-global";

import type { Dashboard } from "@monitor/views/dashboard/dashboard.types";
import { clockTime, countdown } from "@monitor/views/dashboard/lib/format";

type PageHeaderProps = {
  dashboard: Dashboard | null;
  refreshing: boolean;
  lastRefreshedAt: number | null;
  nextRefreshAt: number | null;
  now: number;
  onRefresh: () => void;
};

export const PageHeader = ({
  dashboard,
  refreshing,
  lastRefreshedAt,
  nextRefreshAt,
  now,
  onRefresh,
}: PageHeaderProps): React.JSX.Element => (
  <header className="app-header surface shallow">
    <div className="app-header__title">
      <h1>Repository health</h1>
      <span className="app-header__summary">
        {dashboard
          ? `${dashboard.summary.repository_count} repositories · ${dashboard.summary.failed_count} failed · ${dashboard.summary.in_progress_count} running`
          : "Connecting to monitor"}
      </span>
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
        onClick={onRefresh}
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
