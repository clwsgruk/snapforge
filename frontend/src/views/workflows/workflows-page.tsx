import { Tabs } from "@canonical/react-ds-global";
import { useCallback, useMemo } from "react";

import { AppLink, navigate, openHistoryRow, closeHistory, useLocation } from "@monitor/app/router";
import type { Dashboard } from "@monitor/lib/dashboard-types";
import { paginate, positivePage } from "@monitor/lib/pagination";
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

const pageSize = 25;

const historyURL = (view: OperationView, page = 1, operationID?: string, expanded = false): string => {
  const params = new URLSearchParams({ view });

  if (page > 1) params.set("page", String(page));

  if (expanded && operationID) return `/workflows/operations/${encodeURIComponent(operationID)}?${params}`;

  if (operationID) params.set("operation", operationID);

  return `/workflows?${params}`;
};

const tabs = {
  key: "operation-views",
  label: "Snapforge operation status",
  items: views.map((item) => ({
    key: item,
    label: viewLabels[item],
    url: historyURL(item),
  })),
};

const WorkflowsPage = ({ dashboard }: { dashboard: Dashboard | null }): React.JSX.Element => {
  const location = useLocation();
  const params = new URLSearchParams(location.search);
  const expandedID = expandedOperationID(location.pathname);
  const expanded = expandedID !== null;
  const selectedID = expandedID ?? params.get("operation");
  const requestedView = params.get("view");
  const pageParam = params.get("page");
  const view: OperationView = isOperationView(requestedView) ? requestedView : "all";
  const operations = useMemo(() => dashboard?.operations ?? [], [dashboard?.operations]);

  const newest = useMemo(() => newestOperations(operations), [operations]);
  const visibleOperations = newest.filter((operation) => operationMatchesView(operation, view));

  const selectedOperation = operations.find((operation) => operation.id === selectedID);

  const selectedIndex = selectedID ? visibleOperations.findIndex((item) => item.id === selectedID) : -1;

  const requestedPage =
    pageParam !== null ? positivePage(pageParam) : Math.floor(Math.max(0, selectedIndex) / pageSize) + 1;

  const results = paginate(visibleOperations, requestedPage, pageSize);
  const { page } = results;
  const closeDetail = useCallback((): void => closeHistory(historyURL(view, page)), [view, page]);
  const selectOperation = (id: string): void => openHistoryRow(historyURL(view, page, id));
  const operationHref = (id: string, asExpanded: boolean): string => historyURL(view, page, id, asExpanded);

  const changePage = useCallback((next: number): void => navigate(historyURL(view, next)), [view]);

  return (
    <div className="history-page">
      <div hidden={expanded}>
        <Tabs
          aria-label="Filter Snapforge operations by status"
          className="history-tabs"
          currentUrl={historyURL(view)}
          LinkComponent={AppLink}
          navigationRoot={tabs}
        />
        <OperationHistory
          emptyMessage={emptyMessages[view]}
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
