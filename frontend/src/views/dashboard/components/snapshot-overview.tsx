import { Button } from "@canonical/react-ds-global";
import { useRef, useState } from "react";

import { EmptyState } from "@monitor/components/empty-state";
import { StatusIndicator } from "@monitor/components/status-indicator";
import type { Dashboard } from "@monitor/lib/dashboard-types";
import { repositoryName } from "@monitor/lib/repository";
import { newActionRequestID, submitAction } from "@monitor/views/dashboard/lib/submit-action";

type SnapshotOverviewProps = { dashboard: Dashboard; onChanged: () => void };

export const SnapshotOverview = ({ dashboard, onChanged }: SnapshotOverviewProps): React.JSX.Element => {
  const pending = (dashboard.pending_actions ?? []).filter((action) => action.state === "pending");
  const staleCoverage = (dashboard.coverage ?? []).filter((repository) => repository.stale).length;
  const scanRequest = useRef<string | null>(null);
  const [scanBusy, setScanBusy] = useState(false);
  const [scanMessage, setScanMessage] = useState<string | null>(null);
  const [scanError, setScanError] = useState<string | null>(null);
  const [submittedScanRequest, setSubmittedScanRequest] = useState<string | null>(null);
  const scanOperation = (dashboard.operations ?? []).find((operation) => operation.request_id === submittedScanRequest);

  const scan = async (): Promise<void> => {
    if (scanBusy || !dashboard.csrf_token) return;

    scanRequest.current ??= newActionRequestID();
    setScanBusy(true);
    setScanError(null);

    try {
      const submission = await submitAction(
        { request_id: scanRequest.current, action: "scan-now" },
        dashboard.csrf_token,
      );

      setScanMessage(`Scan submitted · ${submission.request_id}. The outcome will arrive in a later snapshot.`);
      setSubmittedScanRequest(submission.request_id);
      scanRequest.current = null;
      onChanged();
    } catch (caught) {
      setScanError(caught instanceof Error ? caught.message : "The scan could not be submitted.");
    } finally {
      setScanBusy(false);
    }
  };

  return (
    <>
      <section className="attention-panel snapshot-overview" aria-labelledby="snapshot-overview-heading">
        <div className="section-heading">
          <div>
            <span className="eyebrow">Data-branch snapshot</span>
            <h2 id="snapshot-overview-heading">Collection status</h2>
          </div>
          <div className="action-card__controls">
            <StatusIndicator
              tone={dashboard.scan_overdue ? "warning" : "success"}
              label={dashboard.scan_overdue ? "Scan overdue" : "Scan within overdue window"}
            />
            <Button
              importance="secondary"
              disabled={scanBusy || !dashboard.mutations_enabled || !dashboard.csrf_token}
              onClick={() => void scan()}
            >
              {scanBusy ? "Submitting scan…" : "Scan now"}
            </Button>
          </div>
        </div>
        {scanMessage && (
          <p className="notification information" role="status">
            {scanOperation
              ? `${scanOperation.label} · ${scanOperation.reason ?? scanOperation.outcome ?? "Outcome recorded"} · ${submittedScanRequest}`
              : scanMessage}
          </p>
        )}
        {scanError && (
          <div className="notification negative" role="alert">
            {scanError}
          </div>
        )}
        <dl className="snapshot-facts">
          <div>
            <dt>Schedule</dt>
            <dd>{dashboard.schedule?.label ?? "hourly at :17 UTC, best effort"}</dd>
          </div>
          <div>
            <dt>Observation time</dt>
            <dd>
              <time dateTime={dashboard.collected_at}>{dashboard.collected_at}</time>
            </dd>
          </div>
          <div>
            <dt>Snapshot generated</dt>
            <dd>
              <time dateTime={dashboard.snapshot_generated_at}>{dashboard.snapshot_generated_at ?? "—"}</time>
            </dd>
          </div>
          <div>
            <dt>Coverage retained from earlier scans</dt>
            <dd>{staleCoverage} repositories</dd>
          </div>
        </dl>
      </section>
      <section className="attention-panel snapshot-actions" aria-labelledby="snapshot-actions-heading">
        <div className="section-heading">
          <div>
            <span className="eyebrow">Operator queue</span>
            <h2 id="snapshot-actions-heading">Pending decisions</h2>
          </div>
          <StatusIndicator tone={pending.length > 0 ? "warning" : "success"} label={`${pending.length} pending`} />
        </div>
        <p className="control-help">Read-only snapshot. Decision controls are unavailable.</p>
        <div className="snapshot-action-list">
          {pending.map((action) => (
            <article key={action.id}>
              <span className="eyebrow">{repositoryName(action.repository)}</span>
              <h3>{action.title}</h3>
              <p>{action.summary}</p>
              <small>Created {action.created_at}</small>
            </article>
          ))}
          {pending.length === 0 && <EmptyState>No decisions pending.</EmptyState>}
        </div>
      </section>
    </>
  );
};
