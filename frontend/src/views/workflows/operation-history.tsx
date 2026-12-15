import { EmptyTableRow } from "@monitor/components/empty-state";
import { HistoryTable, HistoryRow, HistoryCell } from "@monitor/components/history-table";
import { StatusIndicator } from "@monitor/components/status-indicator";
import { TablePagination } from "@monitor/components/table-pagination";
import type { SnapshotOperation } from "@monitor/lib/dashboard-types";
import { humanize } from "@monitor/lib/format";
import { operationLabel, operationScope, operationTitle, operationTone } from "@monitor/lib/operation-presentation";
import type { ResultPage } from "@monitor/lib/pagination";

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
    <HistoryRow
      id={operation.id}
      title={title}
      context={`${operationScope(operation)} · ${operation.id}`}
      label={`Open details for ${accessibleTitle}`}
      rowLabel={`Open details for ${accessibleTitle}`}
      selected={selected}
      onOpen={() => onSelect(operation.id)}
      timestamp={operation.updated_at}
      timeLabel="Updated"
    >
      <HistoryCell label="Outcome">{operationLabel(operation)}</HistoryCell>
      <HistoryCell label="Status">
        <StatusIndicator tone={operationTone(operation)} label={humanize(operation.status)} />
      </HistoryCell>
    </HistoryRow>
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
      <HistoryTable id="operation-results" label="Operations" columns={["Operation", "Outcome", "Status", "Updated"]}>
        {rows.length === 0 && <EmptyTableRow columns={4}>{emptyMessage}</EmptyTableRow>}
        {rows.map((operation) => (
          <OperationHistoryRow
            key={operation.id}
            operation={operation}
            selected={operation.id === selectedID}
            onSelect={onSelect}
          />
        ))}
      </HistoryTable>
      {total > 0 ? (
        <TablePagination
          resultsId="operation-results"
          label="Operation history pages"
          page={page}
          pageCount={pageCount}
          summary={summary}
          onPageChange={onPageChange}
        />
      ) : (
        <p className="history-count muted">{summary}</p>
      )}
    </>
  );
};
