import { EmptyState } from "@monitor/components/empty-state";
import { StatusIndicator } from "@monitor/components/status-indicator";
import type { Dashboard } from "@monitor/lib/dashboard-types";
import { repositoryName } from "@monitor/lib/repository";

export const SnapshotOverview = ({ dashboard }: { dashboard: Dashboard }): React.JSX.Element => {
  const pending = (dashboard.pending_actions ?? []).filter((action) => action.state === "pending");
  const staleCoverage = (dashboard.coverage ?? []).filter((repository) => repository.stale).length;

  return (
    <>
      <section className="attention-panel snapshot-overview" aria-labelledby="snapshot-overview-heading">
        <div className="section-heading">
          <div>
            <span className="eyebrow">Data-branch snapshot</span>
            <h2 id="snapshot-overview-heading">Collection status</h2>
          </div>
          <StatusIndicator
            tone={dashboard.scan_overdue ? "warning" : "success"}
            label={dashboard.scan_overdue ? "Scan overdue" : "Scan within overdue window"}
          />
        </div>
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
