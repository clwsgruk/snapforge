import { useCallback, useEffect, useMemo, useState } from "react";

import { AppLink, navigate, useLocation } from "@monitor/app/router";
import type { ActionEvent, ActionEventPage, Dashboard, ExecutionDetail } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { repositoryName } from "@monitor/lib/repository";
import { getActionEvents, type ActionEventFilters } from "@monitor/views/audit-log/lib/get-action-events";
import { ExecutionDetailView } from "@monitor/views/workflows/execution-detail";
import { cancelExecution, rerunGitHubWorkflow } from "@monitor/views/workflows/lib/execution-actions";
import { getExecution } from "@monitor/views/workflows/lib/get-execution";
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
  const [refreshRevision, setRefreshRevision] = useState(0);
  const requestKey = `${JSON.stringify(filters)}:${page}:${refreshRevision}`;
  const [history, setHistory] = useState<{ key: string; data: ActionEventPage | null; error: string | null }>({
    key: "",
    data: null,
    error: null,
  });
  const [detail, setDetail] = useState<{ id: string; data: ExecutionDetail | null; error: string | null }>({
    id: "",
    data: null,
    error: null,
  });
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    const controller = new AbortController();
    const load = (): void => {
      void getActionEvents(filters, page, controller.signal)
        .then((data) => setHistory({ key: requestKey, data, error: null }))
        .catch((error: unknown) => {
          if (!(error instanceof DOMException && error.name === "AbortError"))
            setHistory({
              key: requestKey,
              data: null,
              error: error instanceof Error ? error.message : "Action history could not be loaded.",
            });
        });
    };
    load();
    const interval = window.setInterval(load, 60_000);
    return (): void => {
      controller.abort();
      window.clearInterval(interval);
    };
  }, [filters, page, requestKey]);

  useEffect(() => {
    if (!selectedID) return (): void => {};
    const controller = new AbortController();
    void getExecution(selectedID, controller.signal)
      .then((data) => setDetail({ id: selectedID, data, error: null }))
      .catch((error: unknown) => {
        if (!(error instanceof DOMException && error.name === "AbortError"))
          setDetail({
            id: selectedID,
            data: null,
            error: error instanceof Error ? error.message : "Execution details could not be loaded.",
          });
      });
    return (): void => controller.abort();
  }, [selectedID]);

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
  const pageData = history.key === requestKey ? history.data : null;
  const loadError = history.key === requestKey ? history.error : null;
  const selectedDetail = detail.id === selectedID ? detail.data : null;
  const detailError = detail.id === selectedID && detail.error ? { id: detail.id, message: detail.error } : null;

  const cancel = async (): Promise<void> => {
    if (!selectedDetail || !dashboard?.csrf_token) return;
    setBusy(true);
    try {
      await cancelExecution(selectedDetail.id, dashboard.csrf_token);
      onChanged();
      setRefreshRevision((current) => current + 1);
    } catch (error) {
      setDetail({
        id: selectedDetail.id,
        data: selectedDetail,
        error: error instanceof Error ? error.message : "Cancellation failed.",
      });
    } finally {
      setBusy(false);
    }
  };
  const rerun = async (): Promise<void> => {
    if (!selectedDetail || !dashboard?.csrf_token) return;
    setBusy(true);
    try {
      const id = await rerunGitHubWorkflow(selectedDetail.id, dashboard.csrf_token);
      onChanged();
      setRefreshRevision((current) => current + 1);
      selectExecution(id);
    } catch (error) {
      setDetail({
        id: selectedDetail.id,
        data: selectedDetail,
        error: error instanceof Error ? error.message : "GitHub workflow rerun failed.",
      });
    } finally {
      setBusy(false);
    }
  };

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
          <label>
            <span>Repository</span>
            <select value={filters.repository} onChange={(event) => setFilter("repository", event.target.value)}>
              <option value="">All repositories</option>
              {(pageData?.facets.repositories ?? []).map((repository) => (
                <option value={repository} key={repository}>
                  {repositoryName(repository)}
                </option>
              ))}
            </select>
          </label>
          <label>
            <span>Action</span>
            <select value={filters.action} onChange={(event) => setFilter("action", event.target.value)}>
              <option value="">All actions</option>
              {(pageData?.facets.actions ?? []).map((action) => (
                <option value={action} key={action}>
                  {actionLabel(action)}
                </option>
              ))}
            </select>
          </label>
          <label>
            <span>Actor</span>
            <select value={filters.actor} onChange={(event) => setFilter("actor", event.target.value)}>
              <option value="">All actors</option>
              {(pageData?.facets.actors ?? []).map((actor) => (
                <option value={actor} key={actor}>
                  {actor}
                </option>
              ))}
            </select>
          </label>
          <label>
            <span>From</span>
            <input type="date" value={filters.from} onChange={(event) => setFilter("from", event.target.value)} />
          </label>
          <label>
            <span>To</span>
            <input type="date" value={filters.to} onChange={(event) => setFilter("to", event.target.value)} />
          </label>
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
        {pageData && <ActionEventTable events={pageData.events} selectedID={selectedID} onSelect={selectExecution} />}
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
  if (events.length === 0)
    return (
      <div className="empty-state compact-empty">
        <h3>No actions found</h3>
        <p>Adjust the filters or check back after Snapforge completes an action.</p>
      </div>
    );
  return (
    <div className="audit-table-shell">
      <table className="monitor-table audit-table">
        <thead>
          <tr>
            <th>Action</th>
            <th>Context</th>
            <th>Actor</th>
            <th>When</th>
          </tr>
        </thead>
        <tbody>
          {events.map((event) => (
            <tr
              aria-label={`Open run for ${actionLabel(event.action)}`}
              className={event.execution_id === selectedID ? "is-selected" : undefined}
              key={event.id}
              onClick={() => onSelect(event.execution_id)}
              onKeyDown={(keyEvent) => {
                if (keyEvent.target !== keyEvent.currentTarget || (keyEvent.key !== "Enter" && keyEvent.key !== " "))
                  return;
                keyEvent.preventDefault();
                onSelect(event.execution_id);
              }}
              tabIndex={0}
            >
              <td>
                <strong>{actionLabel(event.action)}</strong>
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
    </div>
  );
};

export default AuditLogPage;
