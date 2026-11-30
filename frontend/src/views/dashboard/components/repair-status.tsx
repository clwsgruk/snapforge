import { EmptyState } from "@monitor/components/empty-state";
import { StatusIndicator } from "@monitor/components/status-indicator";
import type { SnapshotOperation } from "@monitor/lib/dashboard-types";
import { repositoryName } from "@monitor/lib/repository";
import { ExternalLink } from "@monitor/views/dashboard/components/external-link";

const repairTone = (repair: SnapshotOperation): "success" | "error" | "information" => {
  if (repair.status === "failed") return "error";

  if (repair.status === "succeeded") return "success";

  return "information";
};

const runURL = (operation: SnapshotOperation): string | undefined => {
  const run = operation.phases[0]?.run;

  return run
    ? `https://github.com/${run.repository}/actions/runs/${run.run_id}/attempts/${run.run_attempt}`
    : undefined;
};

export const RepairStatus = ({ operations }: { operations: SnapshotOperation[] }): React.JSX.Element => {
  const repairs = operations.filter((operation) => operation.kind === "repair");

  return (
    <section className="attention-panel" aria-labelledby="repair-status-heading">
      <div className="section-heading">
        <div>
          <span className="eyebrow">Repair operations</span>
          <h2 id="repair-status-heading">Repair status</h2>
        </div>
      </div>
      <div className="repair-status-list">
        {repairs.map((repair) => {
          const attempts = repair.attempts ?? [];

          return (
            <article className="repair-status-card" key={repair.id}>
              <div className="repair-status-card__heading">
                <div>
                  <span className="eyebrow">{repositoryName(repair.subject?.repository ?? "Unknown repository")}</span>
                  <h3>{repair.label}</h3>
                </div>
                <StatusIndicator tone={repairTone(repair)} label={repair.status} />
              </div>
              {repair.reason && <p>{repair.reason}</p>}
              <div className="repair-status-card__meta">
                <span>Updated {repair.updated_at}</span>
                <ExternalLink url={runURL(repair)} label="Open Actions run" />
              </div>
              {attempts.length > 0 && (
                <ol className="repair-attempts">
                  {attempts.map((attempt) => (
                    <li key={attempt.iteration}>
                      <strong>Attempt {attempt.iteration}</strong>
                      <span>{attempt.status}</span>
                      {attempt.failed_validator && <span>Failed validator: {attempt.failed_validator}</span>}
                      {attempt.diagnostic && <p>{attempt.diagnostic}</p>}
                    </li>
                  ))}
                </ol>
              )}
            </article>
          );
        })}
        {repairs.length === 0 && <EmptyState>No repair operations recorded.</EmptyState>}
      </div>
    </section>
  );
};
