import "@monitor/components/status-bar.css";

type StatusBarProps = {
  lastUpdatedAt: number | null;
  version: string | undefined;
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

export const StatusBar = ({ lastUpdatedAt, version }: StatusBarProps): React.JSX.Element => {
  const displayVersion = version ? version.slice(0, 12) : "—";

  return (
    <footer className="status-bar">
      <span className="status-bar__version" title={version}>
        Version: {displayVersion}
      </span>
      <span aria-live="polite" className="status-bar__updated">
        Last Updated: <strong>{clockTime(lastUpdatedAt)}</strong>
      </span>
    </footer>
  );
};
