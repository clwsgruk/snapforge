import { AppLink } from "@monitor/app/router";
import type { SnapshotOperation } from "@monitor/lib/dashboard-types";
import { retryLineage } from "@monitor/views/workflows/lib/operation-graph";
import { operationLabel, operationTitle } from "@monitor/views/workflows/lib/operation-presentation";

export const OperationLineage = ({
  operation,
  operations,
  expanded,
  operationHref,
}: {
  operation: SnapshotOperation;
  operations: SnapshotOperation[];
  expanded: boolean;
  operationHref: (id: string, expanded: boolean) => string;
}): React.JSX.Element | null => {
  const chain = retryLineage(operation.id, operations);
  const parentID = operation.lineage?.parent_operation_id;
  const parent = operations.find((candidate) => candidate.id === parentID);

  if (chain.length < 2 && !parentID) return null;

  return (
    <section className="operation-lineage" aria-labelledby="operation-lineage-heading">
      <h3 id="operation-lineage-heading">Operation lineage</h3>
      {parentID && (
        <p>
          Started by{" "}
          {parent ? (
            <AppLink href={operationHref(parent.id, expanded)}>
              {operationTitle(parent)} · {parent.id}
            </AppLink>
          ) : (
            <span>{parentID} (outside this snapshot)</span>
          )}
        </p>
      )}
      {operation.lineage?.retry_of && chain.length < 2 && (
        <p>Retries {operation.lineage.retry_of}, which is outside this snapshot.</p>
      )}
      {chain.length > 1 && (
        <ol>
          {chain.map((item, index) => (
            <li key={item.id}>
              {item.id === operation.id ? (
                <strong aria-current="step">
                  {operationTitle(item)} · {operationLabel(item)}
                </strong>
              ) : (
                <AppLink href={operationHref(item.id, expanded)}>
                  {operationTitle(item)} · {operationLabel(item)}
                </AppLink>
              )}
              <small>
                {index === 0 ? "Initial operation" : `Retries ${chain[index - 1]?.id ?? "previous operation"}`} ·{" "}
                {item.id}
              </small>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
};
