import "@monitor/components/status-bar.css";

type StatusBarProps = {
  lastUpdatedAt: number | null;
  version: string | undefined;
  observedAt?: string;
  generatedAt?: string;
};

const clockTime = (value: number | null): string => {
  if (value === null) return "—";

  const formatted = new Intl.DateTimeFormat(undefined, {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
    timeZone: "UTC",
  }).format(value);

  return `${formatted} UTC`;
};

export const StatusBar = ({ lastUpdatedAt, version, observedAt, generatedAt }: StatusBarProps): React.JSX.Element => {
  const displayVersion = version ? version.slice(0, 12) : "—";

  return (
    <footer className="status-bar">
      <span className="status-bar__version" title={version}>
        Version: {displayVersion}
      </span>
      {observedAt && (
        <span className="status-bar__updated">
          Observation: <time dateTime={observedAt}>{observedAt}</time>
        </span>
      )}
      {generatedAt && (
        <span className="status-bar__updated">
          Snapshot generated: <time dateTime={generatedAt}>{generatedAt}</time>
        </span>
      )}
      <span aria-live="polite" className="status-bar__updated">
        Browser refresh: <strong>{clockTime(lastUpdatedAt)}</strong>
      </span>
    </footer>
  );
};
