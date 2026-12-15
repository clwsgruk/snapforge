import { Button, Spinner } from "@canonical/react-ds-global";

import { expandedOperationID } from "@monitor/app/operation-route";
import { navigate, openHistoryRow, closeHistory, useLocation } from "@monitor/app/router";
import { DetailSections } from "@monitor/components/detail-sections";
import { EmptyTableRow } from "@monitor/components/empty-state";
import { EventDetail } from "@monitor/components/event-detail";
import { FilterField, RepositoryFilter, SelectFilter } from "@monitor/components/filter-field";
import { GitHubLink } from "@monitor/components/github-link";
import { HistoryDetail } from "@monitor/components/history-detail";
import { HistoryTable, HistoryRow, HistoryCell } from "@monitor/components/history-table";
import { HistoryToolbar } from "@monitor/components/history-toolbar";
import { OperationDetailView } from "@monitor/components/operation/operation-detail";
import { WorkflowRuns } from "@monitor/components/operation/operation-phases";
import { OwningOperation } from "@monitor/components/operation/owning-operation";
import { StatusIndicator } from "@monitor/components/status-indicator";
import { TablePagination } from "@monitor/components/table-pagination";
import { usePolledResource } from "@monitor/hooks/use-polled-resource";
import type { ActionEvent, ActionEventPage, Dashboard, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { humanize } from "@monitor/lib/format";
import { positivePage } from "@monitor/lib/pagination";
import { repositoryName } from "@monitor/lib/repository";
import {
  actionEventsURL,
  getActionEvents,
  type ActionEventFilters,
} from "@monitor/views/audit-log/lib/get-action-events";

const actorTypes = [
  { key: "", label: "All" },
  { key: "operator", label: "Operator" },
  { key: "snapforge", label: "Service" },
];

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
  detail?: { operationID: string; eventID?: string; expanded?: boolean; mode?: "operation" },
): string => {
  const query = new URLSearchParams();

  for (const [name, value] of Object.entries(filters)) if (value) query.set(name, value);

  if (page > 1) query.set("page", String(page));

  if (detail && !detail.expanded) query.set("operation", detail.operationID);

  if (detail?.eventID) query.set("event", detail.eventID);

  if (detail?.mode) query.set("detail", detail.mode);

  const pathname = detail?.expanded ? `/audit-log/runs/${encodeURIComponent(detail.operationID)}` : "/audit-log";
  const suffix = query.toString();

  return suffix ? `${pathname}?${suffix}` : pathname;
};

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
        optionLabel={humanize}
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

type AuditRead = ReturnType<typeof usePolledResource<ActionEventPage>>;

const AuditError = ({ read }: { read: AuditRead }): React.JSX.Element | null =>
  read.error ? (
    <div className="notification negative" role="alert">
      {read.error}
      <Button type="button" importance="secondary" onClick={read.refresh}>
        Retry
      </Button>
    </div>
  ) : null;

const AuditResults = ({
  filters,
  page,
  expanded,
  read,
  eventID,
  showError,
}: {
  filters: ActionEventFilters;
  page: number;
  expanded: boolean;
  read: AuditRead;
  eventID?: string;
  showError: boolean;
}): React.JSX.Element => {
  const pageData = read.data;

  const selectEvent = (event: ActionEvent): void =>
    openHistoryRow(auditURL(filters, page, { operationID: event.execution_id, eventID: event.id }));

  return (
    <div hidden={expanded}>
      <AuditToolbar filters={filters} facets={pageData?.facets} hidden={expanded} />
      <div id="action-history-results" role="region" aria-label="Action history results" tabIndex={-1}>
        {showError && <AuditError read={read} />}
        {read.loading && (
          <div className="loading-state" role="status">
            <Spinner /> Loading action history
          </div>
        )}
        {pageData && (!read.error || pageData.events.length > 0) && (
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
  );
};

const EventSections = ({
  event,
  operation,
  href,
}: {
  event: ActionEvent;
  operation?: SnapshotOperation;
  href: string;
}): React.JSX.Element => (
  <DetailSections
    sections={[
      {
        label: "Event",
        content: (
          <>
            <EventDetail event={event} />
            {operation ? (
              <OwningOperation operation={operation} href={href} />
            ) : (
              <p role="alert">Operation {event.execution_id} is not present in this snapshot.</p>
            )}
          </>
        ),
      },
      ...(operation ? [{ label: "GitHub Actions", content: <WorkflowRuns operation={operation} /> }] : []),
    ]}
  />
);

const AuditEventDetail = ({
  eventID,
  selectedID,
  selectedOperation,
  read,
  modeHref,
  expanded,
  href,
  closeDetail,
}: {
  eventID: string;
  selectedID: string;
  selectedOperation?: SnapshotOperation;
  read: AuditRead;
  modeHref: string;
  expanded: boolean;
  href: string;
  closeDetail: () => void;
}): React.JSX.Element => {
  const currentEvent = [...(selectedOperation?.audit_events ?? []), ...(read.data?.events ?? [])].find(
    (event) => event.id === eventID && event.execution_id === selectedID,
  );

  return (
    <HistoryDetail
      kind="audit"
      status={currentEvent && <StatusIndicator tone="success" label="Recorded" />}
      selectedID={eventID}
      returnRowID={eventID}
      resultsID="action-history-results"
      title={currentEvent ? humanize(currentEvent.action) : "Audit event"}
      context={currentEvent?.repository ?? "Audit Log"}
      indexLabel="action history"
      closeLabel="Close audit event details"
      expanded={expanded}
      modeHref={modeHref}
      onClose={closeDetail}
    >
      <AuditError read={read} />
      {currentEvent && <EventSections event={currentEvent} operation={selectedOperation} href={href} />}
      {!currentEvent && !read.error && (
        <p role="status">{read.data ? "This audit event is unavailable in this snapshot." : "Loading audit event…"}</p>
      )}
    </HistoryDetail>
  );
};

const AuditLogPage = ({ dashboard }: { dashboard: Dashboard | null }): React.JSX.Element => {
  const { pathname, search } = useLocation();
  const params = new URLSearchParams(search);
  const filters = filtersFrom(params);
  const page = positivePage(params.get("page"));
  const expandedID = expandedOperationID(pathname);
  const expanded = expandedID !== null;
  const selectedID = expandedID ?? params.get("operation");
  const eventID = params.get("event") ?? undefined;
  const eventView = eventID && params.get("detail") !== "operation";

  // Follow the dashboard checkpoint, or poll the independent index when no snapshot is available.
  const revision = params.get("revision") ?? dashboard?.data_sha ?? null;
  const url = actionEventsURL(filters, page, revision);

  const read = usePolledResource(
    url,
    (signal) => getActionEvents(url, signal),
    "Action history could not be loaded.",
    revision === null ? undefined : null,
  );

  const closeDetail = (): void => closeHistory(auditURL(filters, page));

  const operationHref = (operationID: string, asExpanded: boolean): string =>
    auditURL(filters, page, { operationID, expanded: asExpanded, eventID, mode: "operation" });

  const operations = dashboard?.operations ?? [];
  const selectedOperation = operations.find((operation) => operation.id === selectedID);

  return (
    <section className="history-page">
      <AuditResults
        filters={filters}
        page={page}
        expanded={expanded}
        read={read}
        eventID={eventID}
        showError={!(eventView && selectedID)}
      />
      {eventView && selectedID && eventID && (
        <AuditEventDetail
          key={eventID}
          eventID={eventID}
          selectedID={selectedID}
          selectedOperation={selectedOperation}
          read={read}
          modeHref={auditURL(filters, page, { operationID: selectedID, expanded: !expanded, eventID })}
          expanded={expanded}
          href={operationHref(selectedID, false)}
          closeDetail={closeDetail}
        />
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
        id={event.id}
        title={humanize(event.action)}
        context={event.execution_id}
        rowLabel={`Open audit event for ${humanize(event.action)}`}
        label={`Open audit event for ${humanize(event.action)} · ${event.execution_id} · ${event.id}`}
        selected={event.id === selectedID}
        onOpen={() => onSelect(event)}
        timestamp={event.occurred_at}
        timeLabel="When"
      >
        <HistoryCell
          label="Context"
          secondary={
            event.external_url && (
              <GitHubLink url={event.external_url}>{event.external_label ?? "View recorded effect"}</GitHubLink>
            )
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
