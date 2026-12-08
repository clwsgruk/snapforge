import { useCallback, useMemo } from "react";

import { navigate, openHistoryRow, closeHistory, useLocation } from "@monitor/app/router";
import { DetailSections } from "@monitor/components/detail-sections";
import { EmptyTableRow } from "@monitor/components/empty-state";
import { FilterField, RepositoryFilter, SelectFilter } from "@monitor/components/filter-field";
import { GitHubLink } from "@monitor/components/github-link";
import { HistoryDetail } from "@monitor/components/history-detail";
import { HistoryTable, HistoryRow, HistoryCell } from "@monitor/components/history-table";
import { HistoryToolbar } from "@monitor/components/history-toolbar";
import { StatusIndicator } from "@monitor/components/status-indicator";
import { TablePagination } from "@monitor/components/table-pagination";
import { usePolledResource } from "@monitor/hooks/use-polled-resource";
import type { ActionEvent, ActionEventPage, Dashboard } from "@monitor/lib/dashboard-types";
import { positivePage } from "@monitor/lib/pagination";
import { repositoryName } from "@monitor/lib/repository";
import { getActionEvents, type ActionEventFilters } from "@monitor/views/audit-log/lib/get-action-events";
import { OperationDetailView } from "@monitor/views/workflows/operation-detail";
import { WorkflowRuns } from "@monitor/views/workflows/operation-phases";
import { OwningOperation } from "@monitor/views/workflows/owning-operation";

import { EventDetail } from "./event-detail";

const actorTypes = [
  { key: "", label: "All" },
  { key: "operator", label: "Operator" },
  { key: "snapforge", label: "Service" },
];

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
  actor_type: actorTypes.find((tab) => tab.key === params.get("actor_type"))?.key ?? "",
  from: params.get("from") ?? "",
  to: params.get("to") ?? "",
});

const auditURL = (
  filters: ActionEventFilters,
  page: number,
  operationID?: string,
  expanded = false,
  eventID?: string,
  fullOperation = false,
): string => {
  const query = new URLSearchParams();

  for (const [name, value] of Object.entries(filters)) if (value) query.set(name, value);

  if (page > 1) query.set("page", String(page));

  if (operationID && !expanded) query.set("operation", operationID);

  if (eventID) query.set("event", eventID);

  if (fullOperation) query.set("detail", "operation");

  const pathname = expanded && operationID ? `/audit-log/runs/${encodeURIComponent(operationID)}` : "/audit-log";
  const suffix = query.toString();

  return suffix ? `${pathname}?${suffix}` : pathname;
};

const actionLabel = (action: string): string =>
  actionLabels.get(action) ?? action.replaceAll("-", " ").replace(/^./, (value) => value.toUpperCase());

const shortSHA = (sha: string | undefined): string => (sha ? sha.slice(0, 12) : "");

const AuditToolbar = ({
  filters,
  facets,
  hidden,
}: {
  filters: ActionEventFilters;
  facets?: ActionEventPage["facets"];
  hidden: boolean;
}): React.JSX.Element => {
  const setFilter = (name: keyof ActionEventFilters, value: string): void =>
    navigate(auditURL({ ...filters, [name]: value }, 1));

  return (
    <HistoryToolbar
      label="Filter audit log by actor type"
      tabs={actorTypes.map((tab) => ({ ...tab, url: auditURL({ ...filters, actor_type: tab.key }, 1) }))}
      currentUrl={auditURL(filters, 1)}
      activeFilters={
        [filters.repository, filters.action, filters.actor, filters.from, filters.to].filter(Boolean).length
      }
      hidden={hidden}
    >
      <RepositoryFilter
        value={filters.repository}
        options={facets?.repositories ?? []}
        onChange={(value) => setFilter("repository", value)}
      />
      <SelectFilter
        label="Action"
        allLabel="All actions"
        value={filters.action}
        options={facets?.actions ?? []}
        optionLabel={actionLabel}
        onChange={(value) => setFilter("action", value)}
      />
      <SelectFilter
        label="Actor"
        allLabel="All actors"
        value={filters.actor}
        options={facets?.actors ?? []}
        onChange={(value) => setFilter("actor", value)}
      />
      <FilterField label="From">
        <input type="date" value={filters.from} onChange={(event) => setFilter("from", event.target.value)} />
      </FilterField>
      <FilterField label="To">
        <input type="date" value={filters.to} onChange={(event) => setFilter("to", event.target.value)} />
      </FilterField>
    </HistoryToolbar>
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
  const eventID = selectedEvent ?? undefined;
  const { search } = useLocation();
  const eventView = Boolean(eventID) && new URLSearchParams(search).get("detail") !== "operation";

  const selectEvent = (event: ActionEvent): void =>
    openHistoryRow(auditURL(filters, page, event.execution_id, false, String(event.id)));

  const operationHref = (id: string, asExpanded: boolean): string =>
    auditURL(filters, page, id, asExpanded, eventID, true);

  const operations = dashboard?.operations ?? [];
  const selectedOperation = operations.find((operation) => operation.id === selectedID);

  const currentEvent = [...(selectedOperation?.audit_events ?? []), ...(pageData?.events ?? [])].find(
    (event) => String(event.id) === eventID && event.execution_id === selectedID,
  );

  return (
    <section className="history-page">
      <div hidden={expanded}>
        <AuditToolbar filters={filters} facets={pageData?.facets} hidden={expanded} />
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
        {pageData && (pageData.events.length > 0 || pageData.has_previous || pageData.has_next) && (
          <TablePagination
            resultsId="action-history-results"
            label="Action history pages"
            page={pageData.page}
            previousHref={pageData.has_previous ? auditURL(filters, pageData.page - 1) : undefined}
            nextHref={pageData.has_next ? auditURL(filters, pageData.page + 1) : undefined}
          />
        )}
      </div>
      {eventView && selectedID && eventID && (
        <HistoryDetail
          kind="audit"
          status={currentEvent && <StatusIndicator tone="success" label="Recorded" />}
          key={eventID}
          selectedID={eventID}
          returnRowID={eventID}
          resultsID="action-history-results"
          title={currentEvent ? actionLabel(currentEvent.action) : "Audit event"}
          context={currentEvent?.repository ?? "Audit Log"}
          indexLabel="action history"
          closeLabel="Close audit event details"
          expanded={expanded}
          modeHref={auditURL(filters, page, selectedID, !expanded, eventID)}
          onClose={closeDetail}
        >
          {currentEvent ? (
            <DetailSections
              sections={[
                {
                  label: "Event",
                  content: (
                    <>
                      <EventDetail event={currentEvent} />
                      {selectedOperation ? (
                        <OwningOperation operation={selectedOperation} href={operationHref(selectedID, false)} />
                      ) : (
                        <p role="alert">Operation {selectedID} is not present in this snapshot.</p>
                      )}
                    </>
                  ),
                },
                ...(selectedOperation
                  ? [{ label: "GitHub Actions", content: <WorkflowRuns operation={selectedOperation} /> }]
                  : []),
              ]}
            />
          ) : (
            <p role="status">
              {pageData ? "This audit event is unavailable in this snapshot." : "Loading audit event…"}
            </p>
          )}
        </HistoryDetail>
      )}
      {!eventView && selectedID && (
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
        rowLabel={`Open audit event for ${actionLabel(event.action)}`}
        label={`Open audit event for ${actionLabel(event.action)} · ${event.execution_id} · ${event.id}`}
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
                <GitHubLink url={event.external_url}>{event.external_label ?? "View recorded effect"}</GitHubLink>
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
