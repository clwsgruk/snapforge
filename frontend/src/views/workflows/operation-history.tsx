import { EmptyTableRow } from "@monitor/components/empty-state";
import { StatusIndicator } from "@monitor/components/status-indicator";
import { TableDetailButton } from "@monitor/components/table-detail-button";
import { TableSurface } from "@monitor/components/table-surface";
import type { SnapshotOperation } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import {
  humanize,
  operationLabel,
  operationScope,
  operationTitle,
  operationTone,
} from "@monitor/views/workflows/lib/operation-presentation";
import "@monitor/views/workflows/operation-history.css";

export const OperationHistory = ({
  operations,
  emptyMessage,
  selectedID,
  onSelect,
}: {
  operations: SnapshotOperation[];
  emptyMessage: string;
  selectedID: string | null;
  onSelect: (id: string) => void;
}): React.JSX.Element => (
  <>
    <div className="operation-history-heading">
      <div>
        <span className="eyebrow">Data-branch record</span>
        <h2 id="workflow-list-heading">Operation history</h2>
      </div>
      <span className="muted">
        {operations.length} {operations.length === 1 ? "operation" : "operations"}
      </span>
    </div>
    <TableSurface className="workflow-table-shell">
      <table className="monitor-table operation-table">
        <thead>
          <tr>
            <th>Operation</th>
            <th>Outcome</th>
            <th>Status</th>
            <th>Updated</th>
          </tr>
        </thead>
        {operations.length === 0 && (
          <tbody>
            <EmptyTableRow columns={4}>{emptyMessage}</EmptyTableRow>
          </tbody>
        )}
        {operations.map((operation) => {
          const title = `${operationTitle(operation)} operation`;
          const accessibleTitle = `${title} ${operation.id}`;

          return (
            <tbody key={operation.id}>
              <tr
                aria-label={`Open details for ${accessibleTitle}`}
                className={`operation-row detail-row${operation.id === selectedID ? " is-selected" : ""}`}
                onClick={(event) => {
                  event.currentTarget.querySelector("button")?.focus();
                  onSelect(operation.id);
                }}
              >
                <td>
                  <span className="operation-identity">
                    <TableDetailButton
                      aria-label={`Open details for ${accessibleTitle}`}
                      onClick={(event) => {
                        event.stopPropagation();
                        event.currentTarget.focus();
                        onSelect(operation.id);
                      }}
                    >
                      {title}
                    </TableDetailButton>
                    <small>
                      {operationScope(operation)} · {operation.id}
                    </small>
                  </span>
                </td>
                <td className="operation-table__outcome">{operationLabel(operation)}</td>
                <td>
                  <StatusIndicator tone={operationTone(operation)} label={humanize(operation.status)} />
                </td>
                <td>
                  <time dateTime={operation.updated_at} title={operation.updated_at}>
                    {relativeTime(operation.updated_at)}
                  </time>
                </td>
              </tr>
            </tbody>
          );
        })}
      </table>
    </TableSurface>
  </>
);
