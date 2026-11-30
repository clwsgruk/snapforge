import { StatusIndicator } from "@monitor/components/status-indicator";
import type { BranchMeasurement } from "@monitor/lib/dashboard-types";

import "./branch-measurement.css";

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

const formatCount = (value: number): string => new Intl.NumberFormat("en-US").format(value);

export const BranchMeasurementPanel = ({ measurement }: { measurement: BranchMeasurement }): React.JSX.Element => {
  const { measure } = measurement;
  const flagged = measurement.snapshot_over_limit || measurement.history_over_limit;

  return (
    <section className="attention-panel branch-measurement" aria-labelledby="branch-measurement-heading">
      <div className="section-heading">
        <div>
          <span className="eyebrow">Weekly measurement</span>
          <h2 id="branch-measurement-heading">Data-branch growth</h2>
        </div>
        <StatusIndicator
          tone={flagged ? "warning" : "success"}
          label={flagged ? "Threshold review flagged" : "Below growth thresholds"}
        />
      </div>
      <dl className="snapshot-facts branch-measurement__facts">
        <div>
          <dt>Current tree</dt>
          <dd>{formatBytes(measure.tree_bytes)}</dd>
        </div>
        <div>
          <dt>dashboard.json</dt>
          <dd>
            {formatBytes(measure.dashboard_bytes)}
            {measurement.snapshot_over_limit && <small>Over 5 MiB · archive planning flagged</small>}
          </dd>
        </div>
        <div>
          <dt>Reachable history</dt>
          <dd>
            {formatBytes(measure.reachable_history_bytes)}
            {measurement.history_over_limit && <small>Over 250 MiB · rotation review flagged</small>}
          </dd>
        </div>
        <div>
          <dt>Weekly growth</dt>
          <dd>+{formatBytes(measure.weekly_growth_bytes)}</dd>
        </div>
        <div>
          <dt>Files</dt>
          <dd>{formatCount(measure.file_count)}</dd>
        </div>
        <div>
          <dt>Commits</dt>
          <dd>{formatCount(measure.commit_count)}</dd>
        </div>
        <div>
          <dt>Snapshot fetch</dt>
          <dd>{formatCount(measure.snapshot_fetch_ms)} ms</dd>
        </div>
        <div>
          <dt>Measured at</dt>
          <dd>
            <time dateTime={measurement.measured_at}>{measurement.measured_at}</time>
          </dd>
        </div>
      </dl>
      <p className="control-help">
        Thresholds raise flags only. This measurement did not compact the snapshot or rotate history.
      </p>
    </section>
  );
};
