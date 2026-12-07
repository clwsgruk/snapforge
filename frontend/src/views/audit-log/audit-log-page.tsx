import { useCallback, useMemo } from "react";

import { navigate, openHistoryRow, closeHistory, useLocation } from "@monitor/app/router";
import { EmptyTableRow } from "@monitor/components/empty-state";
import { FilterField } from "@monitor/components/filter-field";
import { HistoryTable, HistoryRow, HistoryCell } from "@monitor/components/history-table";
import { TablePagination } from "@monitor/components/table-pagination";
import { usePolledResource } from "@monitor/hooks/use-polled-resource";
import type { ActionEvent, ActionEventPage, Dashboard } from "@monitor/lib/dashboard-types";
import { positivePage } from "@monitor/lib/pagination";
import { repositoryName } from "@monitor/lib/repository";
import { getActionEvents, type ActionEventFilters } from "@monitor/views/audit-log/lib/get-action-events";
import { OperationDetailView } from "@monitor/views/workflows/operation-detail";
import "@monitor/views/audit-log/audit-log.css";

const actionLabels = new Map([
  ["commented", "Commented"],
  ["reran-workflow", "Reran workflow"],
  ["pushed-branch", "Pushed branch"],
  ["opened-pull-request", "Opened pull request"],
  ["requested-rerun", "Requested rerun"],
  ["cancelled-run", "Cancelled run"],
  ["approved-remediation", "Approved remediation"],
  ["rejected-remediation", "Rejected remediation"],
  ["requested-revision", "Requested revision"],
  ["dismissed-repair", "Dismissed repair"],
  ["acknowledged-finding", "Acknowledged finding"],
]);

const expandedOperationID = (pathname: string): string | null => {
  const prefix = "/audit-log/runs/";

  if (!pathname.startsWith(prefix)) return null;

  try {
    return decodeURIComponent(pathname.slice(prefix.length).split("/")[0] ?? "") || null;
  } catch {
    return null;
  }
};

const filtersFrom = (params: URLSearchParams): ActionEventFilters => ({
  repository: params.get("repository") ?? "",
  action: params.get("action") ?? "",
  actor: params.get("actor") ?? "",
  from: params.get("from") ?? "",
  to: params.get("to") ?? "",
});

const auditURL = (
  filters: ActionEventFilters,
  page: number,
  operationID?: string,
  expanded = false,
  eventID?: string,
): string => {
  const query = new URLSearchParams();

  for (const [name, value] of Object.entries(filters)) if (value) query.set(name, value);

  if (page > 1) query.set("page", String(page));

  if (operationID && !expanded) query.set("operation", operationID);

  if (eventID) query.set("event", eventID);

  const pathname = expanded && operationID ? `/audit-log/runs/${encodeURIComponent(operationID)}` : "/audit-log";
  const suffix = query.toString();

  return suffix ? `${pathname}?${suffix}` : pathname;
};

const actionLabel = (action: string): string =>
  actionLabels.get(action) ?? action.replaceAll("-", " ").replace(/^./, (value) => value.toUpperCase());

const shortSHA = (sha: string | undefined): string => (sha ? sha.slice(0, 12) : "");

const AuditFilters = ({
  filters,
  facets,
}: {
  filters: ActionEventFilters;
  facets?: ActionEventPage["facets"];
}): React.JSX.Element => {
  const setFilter = (name: keyof ActionEventFilters, value: string): void =>
    navigate(auditURL({ ...filters, [name]: value }, 1));

  return (
    <div className="audit-filters" aria-label="Filter action history">
      <FilterField label="Repository">
        <select value={filters.repository} onChange={(event) => setFilter("repository", event.target.value)}>
          <option value="">All repositories</option>
          {(facets?.repositories ?? []).map((repository) => (
            <option value={repository} key={repository}>
              {repositoryName(repository)}
            </option>
          ))}
        </select>
      </FilterField>
      <FilterField label="Action">
        <select value={filters.action} onChange={(event) => setFilter("action", event.target.value)}>
          <option value="">All actions</option>
          {(facets?.actions ?? []).map((action) => (
            <option value={action} key={action}>
              {actionLabel(action)}
            </option>
          ))}
        </select>
      </FilterField>
      <FilterField label="Actor">
        <select value={filters.actor} onChange={(event) => setFilter("actor", event.target.value)}>
          <option value="">All actors</option>
          {(facets?.actors ?? []).map((actor) => (
            <option value={actor} key={actor}>
              {actor}
            </option>
          ))}
        </select>
      </FilterField>
      <FilterField label="From">
        <input type="date" value={filters.from} onChange={(event) => setFilter("from", event.target.value)} />
      </FilterField>
      <FilterField label="To">
        <input type="date" value={filters.to} onChange={(event) => setFilter("to", event.target.value)} />
      </FilterField>
    </div>
  );
};

type AuditHistory = {
  filters: ActionEventFilters;
  page: number;
  expanded: boolean;
  selectedID: string | null;
  selectedEvent: string | null;
  pageData: ActionEventPage | null;
  loadError: string | null;
};

const useAuditHistory = (): AuditHistory => {
  const location = useLocation();
  const params = new URLSearchParams(location.search);
  const filters = useMemo(() => filtersFrom(new URLSearchParams(location.search)), [location.search]);
  const page = positivePage(params.get("page"));
  const expandedID = expandedOperationID(location.pathname);
  const expanded = expandedID !== null;
  const selectedID = expandedID ?? params.get("operation");
  const selectedEvent = params.get("event");
  const requestKey = `${JSON.stringify(filters)}:${page}`;
  const readHistory = useCallback((signal: AbortSignal) => getActionEvents(filters, page, signal), [filters, page]);

  const { data: pageData, error: loadError } = usePolledResource(
    requestKey,
    readHistory,
    "Action history could not be loaded.",
  );

  return { filters, page, expanded, selectedID, selectedEvent, pageData, loadError };
};

const AuditLogPage = ({ dashboard }: { dashboard: Dashboard | null }): React.JSX.Element => {
  const { filters, page, expanded, selectedID, selectedEvent, pageData, loadError } = useAuditHistory();
  const closeDetail = useCallback((): void => closeHistory(auditURL(filters, page)), [filters, page]);
  const originEvent = selectedEvent ?? pageData?.events.find((event) => event.execution_id === selectedID)?.id;
  const eventID = originEvent === undefined ? undefined : String(originEvent);

  const selectEvent = (event: ActionEvent): void =>
    openHistoryRow(auditURL(filters, page, event.execution_id, false, String(event.id)));

  const operationHref = (id: string, asExpanded: boolean): string => auditURL(filters, page, id, asExpanded, eventID);
  const operations = dashboard?.operations ?? [];
  const selectedOperation = operations.find((operation) => operation.id === selectedID);

  return (
    <section className="history-page">
      <div hidden={expanded}>
        <AuditFilters filters={filters} facets={pageData?.facets} />
        <div id="action-history-results" role="region" aria-label="Action history results" tabIndex={-1}>
          {loadError && (
            <div className="notification negative" role="alert">
              {loadError}
            </div>
          )}
          {!pageData && !loadError && (
            <div className="loading-state" role="status">
              <span className="loading-indicator" /> Loading action history
            </div>
          )}
          {pageData && (!loadError || pageData.events.length > 0) && (
            <ActionEventTable events={pageData.events} selectedID={eventID} onSelect={selectEvent} />
          )}
        </div>
        {pageData && (
          <TablePagination
            resultsId="action-history-results"
            label="Action history pages"
            page={pageData.page}
            previousHref={pageData.has_previous ? auditURL(filters, pageData.page - 1) : undefined}
            nextHref={pageData.has_next ? auditURL(filters, pageData.page + 1) : undefined}
          />
        )}
      </div>
      {selectedID && (
        <OperationDetailView
          revision={dashboard?.data_sha}
          controllerRepository={dashboard?.controller_repository}
          expanded={expanded}
          indexLabel="action history"
          operation={selectedOperation}
          operationHref={operationHref}
          operations={operations}
          selectedID={selectedID}
          returnRowID={eventID}
          resultsID="action-history-results"
          onClose={closeDetail}
        />
      )}
    </section>
  );
};

const ActionEventTable = ({
  events,
  selectedID,
  onSelect,
}: {
  events: ActionEvent[];
  selectedID?: string;
  onSelect: (event: ActionEvent) => void;
}): React.JSX.Element => (
  <HistoryTable label="Audit log" columns={["Action", "Context", "Actor", "When"]}>
    {events.length === 0 && <EmptyTableRow columns={4}>No actions found.</EmptyTableRow>}
    {events.map((event) => (
      <HistoryRow
        key={event.id}
        id={String(event.id)}
        title={actionLabel(event.action)}
        context={event.execution_id}
        rowLabel={`Open run for ${actionLabel(event.action)}`}
        label={`Open run for ${actionLabel(event.action)} · ${event.execution_id} · ${event.id}`}
        selected={String(event.id) === selectedID}
        onOpen={() => onSelect(event)}
        timestamp={event.occurred_at}
        timeLabel="When"
      >
        <HistoryCell
          label="Context"
          secondary={
            <>
              {event.branch && (
                <span>
                  {event.branch}
                  {event.commit_sha ? ` · ${shortSHA(event.commit_sha)}` : ""}
                </span>
              )}
              {event.branch && event.external_url && " · "}
              {event.external_url && (
                <a className="app-link" href={event.external_url} target="_blank" rel="noreferrer">
                  {event.external_label ?? "View external result"}
                  <span className="monitor-visually-hidden"> (opens in a new tab)</span>
                </a>
              )}
            </>
          }
        >
          {event.repository ? repositoryName(event.repository) : "All repositories"}
        </HistoryCell>
        <HistoryCell label="Actor" secondary={event.actor_type === "snapforge" ? "Service" : "Operator"}>
          {event.actor_identity}
        </HistoryCell>
      </HistoryRow>
    ))}
  </HistoryTable>
);

export default AuditLogPage;
