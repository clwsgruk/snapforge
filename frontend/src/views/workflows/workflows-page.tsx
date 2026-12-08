import { useCallback, useMemo } from "react";

import { navigate, openHistoryRow, closeHistory, useLocation } from "@monitor/app/router";
import { RepositoryFilter } from "@monitor/components/filter-field";
import { HistoryToolbar } from "@monitor/components/history-toolbar";
import type { Dashboard } from "@monitor/lib/dashboard-types";
import { pageSize, paginate, positivePage } from "@monitor/lib/pagination";
import {
  isOperationView,
  newestOperations,
  operationMatchesView,
  type OperationView,
} from "@monitor/views/workflows/lib/operation-graph";
import { expandedOperationID } from "@monitor/views/workflows/lib/operation-route";
import { OperationDetailView } from "@monitor/views/workflows/operation-detail";
import { OperationHistory } from "@monitor/views/workflows/operation-history";

const views: OperationView[] = ["all", "in-flight", "failed", "completed", "cancelled", "unknown"];

const emptyMessages: Record<OperationView, string> = {
  all: "No operations recorded in this snapshot.",
  "in-flight": "No active operations.",
  failed: "No failed operations.",
  completed: "No completed operations.",
  cancelled: "No cancelled operations.",
  unknown: "No operations with an unknown outcome.",
};

const viewLabels: Record<OperationView, string> = {
  all: "All",
  "in-flight": "Active",
  failed: "Failed",
  completed: "Completed",
  cancelled: "Cancelled",
  unknown: "Unknown",
};

const historyURL = (
  view: OperationView,
  repository: string,
  page = 1,
  operationID?: string,
  expanded = false,
): string => {
  const params = new URLSearchParams({ view });

  if (repository) params.set("repository", repository);

  if (page > 1) params.set("page", String(page));

  if (expanded && operationID) return `/workflows/operations/${encodeURIComponent(operationID)}?${params}`;

  if (operationID) params.set("operation", operationID);

  return `/workflows?${params}`;
};

const WorkflowsPage = ({ dashboard }: { dashboard: Dashboard | null }): React.JSX.Element => {
  const location = useLocation();
  const params = new URLSearchParams(location.search);
  const expandedID = expandedOperationID(location.pathname);
  const expanded = expandedID !== null;
  const selectedID = expandedID ?? params.get("operation");
  const requestedView = params.get("view");
  const repository = params.get("repository") ?? "";
  const pageParam = params.get("page");
  const view: OperationView = isOperationView(requestedView) ? requestedView : "all";
  const operations = useMemo(() => dashboard?.operations ?? [], [dashboard?.operations]);

  const newest = useMemo(() => newestOperations(operations), [operations]);

  const visibleOperations = newest.filter(
    (op) => operationMatchesView(op, view) && (!repository || op.subject?.repository === repository),
  );

  const selectedOperation = operations.find((operation) => operation.id === selectedID);

  const selectedIndex = selectedID ? visibleOperations.findIndex((item) => item.id === selectedID) : -1;

  const requestedPage =
    pageParam !== null ? positivePage(pageParam) : Math.floor(Math.max(0, selectedIndex) / pageSize) + 1;

  const results = paginate(visibleOperations, requestedPage);
  const { page } = results;

  const closeDetail = useCallback(
    (): void => closeHistory(historyURL(view, repository, page)),
    [view, repository, page],
  );

  const selectOperation = (id: string): void => openHistoryRow(historyURL(view, repository, page, id));
  const operationHref = (id: string, asExpanded: boolean): string => historyURL(view, repository, page, id, asExpanded);

  const changePage = (next: number): void => navigate(historyURL(view, repository, next));

  return (
    <div className="history-page">
      <div hidden={expanded}>
        <HistoryToolbar
          label="Filter Snapforge operations by status"
          tabs={views.map((item) => ({ key: item, label: viewLabels[item], url: historyURL(item, repository) }))}
          currentUrl={historyURL(view, repository)}
          activeFilters={Number(Boolean(repository))}
          hidden={expanded}
        >
          <RepositoryFilter
            value={repository}
            options={operations.map((op) => op.subject?.repository ?? "")}
            onChange={(value) => navigate(historyURL(view, value))}
          />
        </HistoryToolbar>
        <OperationHistory
          emptyMessage={repository ? "No operations match these filters." : emptyMessages[view]}
          results={results}
          onPageChange={changePage}
          selectedID={selectedID}
          onSelect={selectOperation}
        />
      </div>
      {selectedID && (
        <OperationDetailView
          revision={dashboard?.data_sha}
          controllerRepository={dashboard?.controller_repository}
          expanded={expanded}
          operation={selectedOperation}
          operationHref={operationHref}
          operations={operations}
          selectedID={selectedID}
          returnRowID={selectedID}
          resultsID="operation-results"
          onClose={closeDetail}
        />
      )}
    </div>
  );
};

export default WorkflowsPage;
