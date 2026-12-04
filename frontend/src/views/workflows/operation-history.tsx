import { EmptyTableRow } from "@monitor/components/empty-state";
import { StatusIndicator } from "@monitor/components/status-indicator";
import { TableDetailButton } from "@monitor/components/table-detail-button";
import { TablePagination } from "@monitor/components/table-pagination";
import { TableSurface } from "@monitor/components/table-surface";
import type { SnapshotOperation } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import type { ResultPage } from "@monitor/lib/pagination";
import {
  humanize,
  operationLabel,
  operationScope,
  operationTitle,
  operationTone,
} from "@monitor/views/workflows/lib/operation-presentation";
import "@monitor/views/workflows/operation-history.css";

const OperationHistoryRow = ({
  operation,
  selected,
  onSelect,
}: {
  operation: SnapshotOperation;
  selected: boolean;
  onSelect: (id: string) => void;
}): React.JSX.Element => {
  const title = `${operationTitle(operation)} operation`;
  const accessibleTitle = `${title} ${operation.id}`;

  return (
    <tbody>
      <tr
        aria-label={`Open details for ${accessibleTitle}`}
        className={`operation-row detail-row${selected ? " is-selected" : ""}`}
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
};

export const OperationHistory = ({
  results,
  onPageChange,
  emptyMessage,
  selectedID,
  onSelect,
}: {
  results: ResultPage<SnapshotOperation>;
  onPageChange: (page: number) => void;
  emptyMessage: string;
  selectedID: string | null;
  onSelect: (id: string) => void;
}): React.JSX.Element => {
  const { rows, page, pageCount, total } = results;
  const summary = `${total} ${total === 1 ? "operation" : "operations"}`;

  return (
    <>
      <TableSurface>
        <table id="operation-results" tabIndex={-1} aria-label="Operations" className="monitor-table operation-table">
          <thead>
            <tr>
              <th>Operation</th>
              <th>Outcome</th>
              <th>Status</th>
              <th>Updated</th>
            </tr>
          </thead>
          {rows.length === 0 && (
            <tbody>
              <EmptyTableRow columns={4}>{emptyMessage}</EmptyTableRow>
            </tbody>
          )}
          {rows.map((operation) => (
            <OperationHistoryRow
              key={operation.id}
              operation={operation}
              selected={operation.id === selectedID}
              onSelect={onSelect}
            />
          ))}
        </table>
      </TableSurface>
      {pageCount > 1 ? (
        <TablePagination
          resultsId="operation-results"
          label="Operation history pages"
          page={page}
          pageCount={pageCount}
          summary={summary}
          onPageChange={onPageChange}
        />
      ) : (
        <p className="operation-count muted">{summary}</p>
      )}
    </>
  );
};
