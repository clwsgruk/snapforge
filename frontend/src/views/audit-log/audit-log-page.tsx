import { useCallback, useEffect, useMemo } from "react";

import { AppLink, navigate, useLocation } from "@monitor/app/router";
import { EmptyTableRow } from "@monitor/components/empty-state";
import { FilterField } from "@monitor/components/filter-field";
import { TableDetailButton } from "@monitor/components/table-detail-button";
import { TableSurface } from "@monitor/components/table-surface";
import { usePolledResource } from "@monitor/hooks/use-polled-resource";
import type { ActionEvent, Dashboard } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { repositoryName } from "@monitor/lib/repository";
import { getActionEvents, type ActionEventFilters } from "@monitor/views/audit-log/lib/get-action-events";
import { ExecutionDetailView } from "@monitor/views/workflows/execution-detail";
import { useExecutionController } from "@monitor/views/workflows/use-execution-controller";
import "@monitor/views/audit-log/audit-log.css";

const actionLabels: Record<string, string> = {
  commented: "Commented",
  "reran-workflow": "Reran workflow",
  "pushed-branch": "Pushed branch",
  "opened-pull-request": "Opened pull request",
  "requested-rerun": "Requested rerun",
  "cancelled-run": "Cancelled run",
  "approved-remediation": "Approved remediation",
  "rejected-remediation": "Rejected remediation",
  "requested-revision": "Requested revision",
  "acknowledged-finding": "Acknowledged finding",
};

const positivePage = (value: string | null): number => {
  const parsed = Number(value);

  return Number.isSafeInteger(parsed) && parsed > 0 ? parsed : 1;
};

const expandedExecutionID = (pathname: string): string | null => {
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

const auditURL = (filters: ActionEventFilters, page: number, executionID?: string, expanded = false): string => {
  const query = new URLSearchParams();

  for (const [name, value] of Object.entries(filters)) if (value) query.set(name, value);

  if (page > 1) query.set("page", String(page));

  if (executionID && !expanded) query.set("execution", executionID);

  const pathname = expanded && executionID ? `/audit-log/runs/${encodeURIComponent(executionID)}` : "/audit-log";
  const suffix = query.toString();

  return suffix ? `${pathname}?${suffix}` : pathname;
};

const actionLabel = (action: string): string =>
  actionLabels[action] ?? action.replaceAll("-", " ").replace(/^./, (value) => value.toUpperCase());

const shortSHA = (sha: string | undefined): string => (sha ? sha.slice(0, 12) : "");

const AuditLogPage = ({
  dashboard,
  onChanged,
}: {
  dashboard: Dashboard | null;
  onChanged: () => void;
}): React.JSX.Element => {
  const location = useLocation();
  const params = new URLSearchParams(location.search);
  const filters = useMemo(() => filtersFrom(new URLSearchParams(location.search)), [location.search]);
  const page = positivePage(params.get("page"));
  const expandedID = expandedExecutionID(location.pathname);
  const expanded = expandedID !== null;
  const selectedID = expandedID ?? params.get("execution");
  const returnID = params.get("return");
  const requestKey = `${JSON.stringify(filters)}:${page}`;
  const readHistory = useCallback((signal: AbortSignal) => getActionEvents(filters, page, signal), [filters, page]);

  const {
    data: pageData,
    error: loadError,
    refresh: refreshHistory,
  } = usePolledResource(requestKey, readHistory, "Action history could not be loaded.");

  useEffect(() => {
    if (!selectedID || expanded) return (): void => {};

    const closeOnEscape = (event: KeyboardEvent): void => {
      if (event.key === "Escape") navigate(auditURL(filters, page));
    };

    window.addEventListener("keydown", closeOnEscape);

    return (): void => window.removeEventListener("keydown", closeOnEscape);
  }, [expanded, filters, page, selectedID]);

  const closeDetail = useCallback((): void => navigate(auditURL(filters, page)), [filters, page]);
  const selectExecution = (id: string): void => navigate(auditURL(filters, page, id));
  const executionHref = (id: string, asExpanded: boolean): string => auditURL(filters, page, id, asExpanded);

  const setFilter = (name: keyof ActionEventFilters, value: string): void =>
    navigate(auditURL({ ...filters, [name]: value }, 1));

  const {
    detail: selectedDetail,
    error: detailError,
    busy,
    cancel,
    rerun,
    retryRemediation,
  } = useExecutionController({
    selectedID,
    csrfToken: dashboard?.csrf_token,
    onChanged,
    refreshHistory,
    selectExecution,
  });

  return (
    <section className={`audit-log-page${expanded ? " audit-log-page--expanded" : ""}`}>
      <div className="audit-log-index">
        <div className="audit-log-intro">
          <div>
            <span className="eyebrow">Completed actions</span>
            <h2>Action history</h2>
            <p>Successful external changes and operator decisions, tied to their Snapforge runs.</p>
          </div>
        </div>
        <div className="audit-filters" aria-label="Filter action history">
          <FilterField label="Repository">
            <select value={filters.repository} onChange={(event) => setFilter("repository", event.target.value)}>
              <option value="">All repositories</option>
              {(pageData?.facets.repositories ?? []).map((repository) => (
                <option value={repository} key={repository}>
                  {repositoryName(repository)}
                </option>
              ))}
            </select>
          </FilterField>
          <FilterField label="Action">
            <select value={filters.action} onChange={(event) => setFilter("action", event.target.value)}>
              <option value="">All actions</option>
              {(pageData?.facets.actions ?? []).map((action) => (
                <option value={action} key={action}>
                  {actionLabel(action)}
                </option>
              ))}
            </select>
          </FilterField>
          <FilterField label="Actor">
            <select value={filters.actor} onChange={(event) => setFilter("actor", event.target.value)}>
              <option value="">All actors</option>
              {(pageData?.facets.actors ?? []).map((actor) => (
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
          <ActionEventTable events={pageData.events} selectedID={selectedID} onSelect={selectExecution} />
        )}
        {pageData && (pageData.has_previous || pageData.has_next) && (
          <nav className="run-pagination" aria-label="Action history pages">
            {pageData.has_previous ? (
              <AppLink href={auditURL(filters, page - 1)}>Previous</AppLink>
            ) : (
              <span aria-disabled="true">Previous</span>
            )}
            <span>Page {pageData.page}</span>
            {pageData.has_next ? (
              <AppLink href={auditURL(filters, page + 1)}>Next</AppLink>
            ) : (
              <span aria-disabled="true">Next</span>
            )}
          </nav>
        )}
      </div>
      {selectedID && (
        <ExecutionDetailView
          actions={dashboard?.action_items ?? []}
          busy={busy}
          classifications={dashboard?.classification_history ?? []}
          detail={selectedDetail}
          error={detailError}
          executions={dashboard?.executions ?? []}
          expanded={expanded}
          executionHref={executionHref}
          findings={dashboard?.findings ?? []}
          indexLabel="action history"
          onCancel={() => void cancel()}
          onRerun={() => void rerun()}
          onRetryRemediation={(guidance) => void retryRemediation(guidance)}
          onClose={closeDetail}
          returnID={returnID}
          selectedID={selectedID}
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
  selectedID: string | null;
  onSelect: (id: string) => void;
}): React.JSX.Element => {
  return (
    <TableSurface className="audit-table-shell">
      <table className="monitor-table monitor-table--stacked audit-table">
        <thead>
          <tr>
            <th>Action</th>
            <th>Context</th>
            <th>Actor</th>
            <th>When</th>
          </tr>
        </thead>
        <tbody>
          {events.length === 0 && <EmptyTableRow columns={4}>No actions found.</EmptyTableRow>}
          {events.map((event) => (
            <tr
              aria-label={`Open run for ${actionLabel(event.action)}`}
              className={`detail-row${event.execution_id === selectedID ? " is-selected" : ""}`}
              key={event.id}
              onClick={(clickEvent) => {
                clickEvent.currentTarget.querySelector("button")?.focus();
                onSelect(event.execution_id);
              }}
            >
              <td>
                <TableDetailButton
                  aria-label={`Open run for ${actionLabel(event.action)}`}
                  onClick={(clickEvent) => {
                    clickEvent.stopPropagation();
                    clickEvent.currentTarget.focus();
                    onSelect(event.execution_id);
                  }}
                >
                  {actionLabel(event.action)}
                </TableDetailButton>
                {event.external_url && (
                  <a
                    className="app-link audit-external-link"
                    href={event.external_url}
                    target="_blank"
                    rel="noreferrer"
                    onClick={(clickEvent) => clickEvent.stopPropagation()}
                  >
                    {event.external_label ?? "View external result"}
                    <span className="visually-hidden"> (opens in a new tab)</span>
                  </a>
                )}
              </td>
              <td>
                <strong>{event.repository ? repositoryName(event.repository) : "All repositories"}</strong>
                {event.branch && (
                  <small>
                    {event.branch}
                    {event.commit_sha ? ` · ${shortSHA(event.commit_sha)}` : ""}
                  </small>
                )}
              </td>
              <td>
                <span>{event.actor_identity}</span>
                <small>{event.actor_type === "snapforge" ? "Service" : "Operator"}</small>
              </td>
              <td>
                <time dateTime={event.occurred_at} title={event.occurred_at}>
                  {relativeTime(event.occurred_at)}
                </time>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableSurface>
  );
};

export default AuditLogPage;
