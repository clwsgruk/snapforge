import { AppLink, followDetail } from "@monitor/app/router";
import { ReviewCard } from "@monitor/components/review-card";
import { UtcTime } from "@monitor/components/utc-time";
import type { SnapshotOperation } from "@monitor/lib/dashboard-types";
import { operationLabel, operationReason, operationTitle } from "@monitor/lib/operation-presentation";

export function OwningOperation({
  operation,
  href,
}: {
  operation: SnapshotOperation;
  href: string;
}): React.JSX.Element {
  return (
    <section>
      <h3>Owning operation</h3>
      <ReviewCard
        title={`${operationTitle(operation)} operation`}
        context={operation.id}
        meta={operationLabel(operation)}
      >
        {operationReason(operation) && <p>{operationReason(operation)}</p>}
        <dl className="history-facts">
          <div>
            <dt>Repository</dt>
            <dd>{operation.subject?.repository || "Controller repository"}</dd>
          </div>
          <div>
            <dt>Updated</dt>
            <dd>
              <UtcTime value={operation.updated_at} />
            </dd>
          </div>
        </dl>
        <AppLink followHref={followDetail} className="app-link" href={href}>
          View owning operation
        </AppLink>
      </ReviewCard>
    </section>
  );
}
