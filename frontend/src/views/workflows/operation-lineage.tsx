import { AppLink, followDetail } from "@monitor/app/router";
import type { SnapshotOperation } from "@monitor/lib/dashboard-types";
import { retryLineage } from "@monitor/views/workflows/lib/operation-graph";
import { operationLabel, operationTitle } from "@monitor/views/workflows/lib/operation-presentation";

export const OperationLineage = ({
  operation,
  operations,
  operationHref,
}: {
  operation: SnapshotOperation;
  operations: SnapshotOperation[];
  operationHref: (id: string, expanded: boolean) => string;
}): React.JSX.Element | null => {
  const chain = retryLineage(operation.id, operations);
  const parentID = operation.lineage?.parent_operation_id;
  const parent = operations.find((candidate) => candidate.id === parentID);

  const retry = chain[0]?.lineage?.retry_of;
  const missingRetry = retry && !operations.some((candidate) => candidate.id === retry);

  if (chain.length < 2 && !parentID && !missingRetry) return null;

  return (
    <section className="operation-lineage" aria-labelledby="operation-lineage-heading">
      <h3 id="operation-lineage-heading">Operation lineage</h3>
      {parentID && (
        <p>
          Started by{" "}
          {parent ? (
            <AppLink followHref={followDetail} href={operationHref(parent.id, false)}>
              {operationTitle(parent)} · {parent.id}
            </AppLink>
          ) : (
            <span>{parentID} (outside this snapshot)</span>
          )}
        </p>
      )}
      {missingRetry && <p>Retries {retry}, which is outside this snapshot.</p>}
      {chain.length > 1 && (
        <ol>
          {chain.map((item) => (
            <li key={item.id}>
              {item.id === operation.id ? (
                <strong aria-current="step">
                  {operationTitle(item)} · {operationLabel(item)}
                </strong>
              ) : (
                <AppLink followHref={followDetail} href={operationHref(item.id, false)}>
                  {operationTitle(item)} · {operationLabel(item)}
                </AppLink>
              )}
              <small>
                {item.lineage?.retry_of ? `Retries ${item.lineage.retry_of}` : "Initial operation"} · {item.id}
              </small>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
};
