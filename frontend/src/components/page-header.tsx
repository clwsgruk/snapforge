type PageHeaderProps = {
  title: string;
  summary: string;
  refreshing: boolean;
  lastRefreshedAt: number | null;
};

const clockTime = (value: number | null): string =>
  value === null
    ? "—"
    : new Intl.DateTimeFormat(undefined, {
        hour: "2-digit",
        minute: "2-digit",
        second: "2-digit",
        hour12: false,
      }).format(value);

export const PageHeader = ({ title, summary, refreshing, lastRefreshedAt }: PageHeaderProps): React.JSX.Element => (
  <header className="app-header">
    <div className="app-header__title">
      <h1>{title}</h1>
      <div className="app-header__metadata">
        <span className="app-header__summary">{summary}</span>
        <span className="refresh-timing" aria-live="polite">
          Last refreshed <strong>{clockTime(lastRefreshedAt)}</strong>
        </span>
      </div>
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
