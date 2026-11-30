import { Tabs } from "@canonical/react-ds-global";
import { useCallback, useEffect, useMemo } from "react";

import { AppLink, navigate, useLocation } from "@monitor/app/router";
import type { Dashboard } from "@monitor/lib/dashboard-types";
import { CollectionStatus } from "@monitor/views/workflows/collection-status";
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

const historyURL = (view: OperationView, operationID?: string): string => {
  const params = new URLSearchParams({ view });

  if (operationID) params.set("operation", operationID);

  return `/workflows?${params}`;
};

const WorkflowsPage = ({
  dashboard,
  onChanged,
}: {
  dashboard: Dashboard | null;
  onChanged: () => void;
}): React.JSX.Element => {
  const location = useLocation();
  const params = new URLSearchParams(location.search);
  const expandedID = expandedOperationID(location.pathname);
  const expanded = expandedID !== null;
  const selectedID = expandedID ?? params.get("operation");
  const requestedView = params.get("view");
  const view: OperationView = isOperationView(requestedView) ? requestedView : "all";
  const operations = useMemo(() => dashboard?.operations ?? [], [dashboard?.operations]);

  const visibleOperations = useMemo(
    () => newestOperations(operations.filter((operation) => operationMatchesView(operation, view))),
    [operations, view],
  );

  const selectedOperation = operations.find((operation) => operation.id === selectedID);

  const closeDetail = useCallback((): void => navigate(historyURL(view)), [view]);
  const selectOperation = useCallback((id: string): void => navigate(historyURL(view, id)), [view]);

  const operationHref = useCallback(
    (id: string, asExpanded: boolean): string =>
      asExpanded ? `/workflows/operations/${encodeURIComponent(id)}?view=${view}` : historyURL(view, id),
    [view],
  );

  useEffect(() => {
    if (!selectedID || expanded) return (): void => {};

    const closeOnEscape = (event: KeyboardEvent): void => {
      if (event.key === "Escape") closeDetail();
    };

    window.addEventListener("keydown", closeOnEscape);

    return (): void => window.removeEventListener("keydown", closeOnEscape);
  }, [closeDetail, expanded, selectedID]);

  const tabs = {
    key: "operation-views",
    label: "Snapforge operation status",
    items: views.map((item) => ({
      key: item,
      label: viewLabels[item],
      url: historyURL(item),
    })),
  };

  return (
    <section
      className={`workflows-page${expanded ? " workflows-page--expanded" : ""}`}
      aria-labelledby={expanded ? undefined : "workflow-list-heading"}
    >
      {!expanded && (
        <div className="workflows-index">
          <div className="operations-intro">
            <span className="eyebrow">GitHub Actions work</span>
            <p>
              Scans, repairs, decisions, applies, sweeps and measurements recorded on the data branch. Open an operation
              to inspect its outcome, lineage, repair attempts and Actions phases.
            </p>
          </div>
          {dashboard?.snapshot_schema_version && <CollectionStatus dashboard={dashboard} onChanged={onChanged} />}
          <Tabs
            aria-label="Filter Snapforge operations by status"
            className="workflow-tabs"
            currentUrl={historyURL(view)}
            LinkComponent={AppLink}
            navigationRoot={tabs}
          />
          <OperationHistory
            emptyMessage={emptyMessages[view]}
            operations={visibleOperations}
            selectedID={selectedID}
            onSelect={selectOperation}
          />
        </div>
      )}
      {selectedID && (
        <OperationDetailView
          controllerRepository={dashboard?.controller_repository}
          expanded={expanded}
          operation={selectedOperation}
          operationHref={operationHref}
          operations={operations}
          selectedID={selectedID}
          onClose={closeDetail}
        />
      )}
    </section>
  );
};

export default WorkflowsPage;
