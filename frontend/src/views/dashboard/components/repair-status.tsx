import { AppLink } from "@monitor/app/router";
import { EmptyState } from "@monitor/components/empty-state";
import { StatusIndicator } from "@monitor/components/status-indicator";
import type { SnapshotOperation } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { repositoryName } from "@monitor/lib/repository";
import { latestActionsRunURL } from "@monitor/views/workflows/lib/operation-graph";
import { operationLabel, operationReason, operationTone } from "@monitor/views/workflows/lib/operation-presentation";
import { OperationLink } from "@monitor/views/workflows/operation-link";

const RepairCard = ({ repair, href }: { repair: SnapshotOperation; href: string }): React.JSX.Element => {
  const attempts = repair.attempts ?? [];

  const hasEvidence = Boolean(
    repair.public_evidence?.length || repair.evidence?.length || attempts.some((attempt) => attempt.evidence?.length),
  );

  const active = repair.status === "pending" || repair.status === "running";
  const runURL = latestActionsRunURL(repair);
  const reason = operationReason(repair);

  return (
    <article className="repair-status-card">
      <div className="repair-status-card__heading">
        <div>
          <span className="eyebrow">{repositoryName(repair.subject?.repository ?? "Unknown repository")}</span>
          <h3>{operationLabel(repair)}</h3>
        </div>
        <StatusIndicator tone={operationTone(repair)} label={repair.status} />
      </div>
      {reason && <p>{reason}</p>}
      {!hasEvidence && (
        <p>{active ? "Waiting for repair logs and patches." : "No logs or patch were published for this repair."}</p>
      )}
      <div className="repair-status-card__meta">
        <AppLink className="app-link" href={href}>
          {hasEvidence ? "View repair evidence" : "View repair details"}
        </AppLink>
        {runURL && <OperationLink url={runURL}>Open repair workflow run</OperationLink>}
        <time dateTime={repair.updated_at} title={repair.updated_at}>
          Updated {relativeTime(repair.updated_at)}
        </time>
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
};

export const RepairStatus = ({
  operations,
  operationHref,
}: {
  operations: SnapshotOperation[];
  operationHref: (id: string) => string;
}): React.JSX.Element => {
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
        {repairs.map((repair) => (
          <RepairCard key={repair.id} repair={repair} href={operationHref(repair.id)} />
        ))}
        {repairs.length === 0 && <EmptyState>No repair operations recorded.</EmptyState>}
      </div>
    </section>
  );
};
