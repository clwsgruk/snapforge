import { relativeTime } from "@monitor/views/dashboard/lib/format";

type StatusBarProps = {
  serviceHealth: string;
  collectedAt?: string;
  repositorySource?: string;
};

export const StatusBar = ({ serviceHealth, collectedAt, repositorySource }: StatusBarProps): React.JSX.Element => (
  <aside className="status-panel surface shallow" aria-label="Monitor status">
    <div className="status-bar">
      <span>
        <span className={`health-dot health-dot--${serviceHealth}`} />
        <strong className="capitalized">{serviceHealth}</strong>
      </span>
      <span className="status-bar__snapshot">
        Snapshot <strong>{relativeTime(collectedAt)}</strong>
      </span>
      <span className="status-bar__source">Inventory: {repositorySource ?? "snapcrafters/tokenator"}</span>
    </div>
  </aside>
);
