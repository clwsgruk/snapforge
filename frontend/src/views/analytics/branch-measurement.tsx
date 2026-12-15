import { Tile } from "@canonical/react-ds-global";

import { UtcTime } from "@monitor/components/utc-time";
import type { BranchMeasurement } from "@monitor/lib/dashboard-types";

const formatBytes = (bytes: number): string => {
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let value = bytes;
  let unit = 0;

  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit += 1;
  }

  let digits = 2;

  if (unit === 0 || value >= 100) digits = 0;
  else if (value >= 10) digits = 1;

  return `${value.toFixed(digits)} ${units[unit]}`;
};

const Capacity = ({
  label,
  bytes,
  limitMiB,
  warning,
}: {
  label: string;
  bytes: number;
  limitMiB: number;
  warning?: string;
}): React.JSX.Element => {
  const percent = (100 * bytes) / (limitMiB * 1024 ** 2);

  return (
    <div className={warning ? "analytics-capacity analytics-capacity--flagged" : "analytics-capacity"}>
      <div className="analytics-chart-label">
        <span>{label}</span>
        <span>
          <strong>{formatBytes(bytes)}</strong> / {limitMiB} MiB
        </span>
      </div>
      <div className="analytics-track" aria-hidden="true">
        <i style={{ width: `${Math.min(percent, 100)}%` }} />
      </div>
      {warning && <small>{warning}</small>}
    </div>
  );
};

export const BranchMeasurementPanel = ({ measurement }: { measurement?: BranchMeasurement }): React.JSX.Element => (
  <Tile role="region" aria-labelledby="branch-measurement-heading">
    <Tile.Header>
      <h2 id="branch-measurement-heading">Data-branch growth</h2>
    </Tile.Header>
    <Tile.Content>
      {measurement ? (
        <Growth measurement={measurement} />
      ) : (
        <p className="analytics-empty">No weekly measurement has been published yet.</p>
      )}
    </Tile.Content>
  </Tile>
);

const Growth = ({ measurement }: { measurement: BranchMeasurement }): React.JSX.Element => {
  const { measure } = measurement;

  return (
    <>
      <div className="analytics-metric">
        <strong>+{formatBytes(measure.weekly_growth_bytes)}</strong>
        <span>history growth in 7 days</span>
      </div>
      <div className="analytics-chart">
        <h3>Storage against review thresholds</h3>
        <Capacity
          label="Dashboard snapshot"
          bytes={measure.dashboard_bytes}
          limitMiB={5}
          warning={measurement.snapshot_over_limit ? "Archive review flagged" : undefined}
        />
        <Capacity
          label="Reachable history"
          bytes={measure.reachable_history_bytes}
          limitMiB={250}
          warning={measurement.history_over_limit ? "Rotation review flagged" : undefined}
        />
      </div>
      <details className="analytics-measure-details">
        <summary>Measurement details</summary>
        <dl>
          <div>
            <dt>Current tree</dt>
            <dd>{formatBytes(measure.tree_bytes)}</dd>
          </div>
          <div>
            <dt>Files</dt>
            <dd>{measure.file_count.toLocaleString("en-US")}</dd>
          </div>
          <div>
            <dt>Commits</dt>
            <dd>{measure.commit_count.toLocaleString("en-US")}</dd>
          </div>
          <div>
            <dt>Snapshot fetch</dt>
            <dd>{measure.snapshot_fetch_ms.toLocaleString("en-US")} ms</dd>
          </div>
        </dl>
      </details>
      <p className="analytics-asof">
        Measured <UtcTime value={measurement.measured_at} />
      </p>
    </>
  );
};
