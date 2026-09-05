import { Button, Tabs } from "@canonical/react-ds-global";
import { useCallback, useEffect, useMemo, useState } from "react";

import { AppLink, navigate, useLocation } from "@monitor/app/router";
import type { Dashboard, Execution, ExecutionDetail, ExecutionPage } from "@monitor/lib/dashboard-types";
import { ExecutionDetailView } from "@monitor/views/workflows/execution-detail";
import {
  cancelExecution,
  rerunGitHubWorkflow,
  startDiscoveryRun,
} from "@monitor/views/workflows/lib/execution-actions";
import { getExecution } from "@monitor/views/workflows/lib/get-execution";
import { getExecutionPage } from "@monitor/views/workflows/lib/get-execution-page";
import { LatestRunSummary, RunHistory } from "@monitor/views/workflows/run-history";

type View = "in-flight" | "failed" | "completed" | "cancelled" | "all";
const views: View[] = ["all", "in-flight", "failed", "completed", "cancelled"];
const isView = (value: string | null): value is View => value !== null && views.some((view) => view === value);
const positivePage = (value: string | null): number => {
  const parsed = Number(value);
  return Number.isSafeInteger(parsed) && parsed > 0 ? parsed : 1;
};
const expandedExecutionID = (pathname: string): string | null => {
  const prefix = "/workflows/runs/";
  if (!pathname.startsWith(prefix)) return null;
  const encoded = pathname.slice(prefix.length).split("/")[0];
  if (!encoded) return null;
  try {
    return decodeURIComponent(encoded);
  } catch {
    return null;
  }
};
const historyURL = (view: View, page: number, executionID?: string): string => {
  const params = new URLSearchParams({ view });
  if (page > 1) params.set("page", String(page));
  if (executionID) params.set("execution", executionID);
  return `/workflows?${params}`;
};
const executionContext = (data: ExecutionPage | null, dashboard: Dashboard | null): Execution[] => {
  const candidates = [
    ...(data?.latest?.executions ?? []),
    ...(data?.runs.flatMap((run) => run.executions) ?? []),
    ...(dashboard?.executions ?? []),
  ];
  const seen = new Set<string>();
  return candidates.filter((item) => {
    if (seen.has(item.id)) return false;
    seen.add(item.id);
    return true;
  });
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
  const expandedID = expandedExecutionID(location.pathname);
  const expanded = expandedID !== null;
  const selectedID = expandedID ?? params.get("execution");
  const returnID = params.get("return");
  const requestedView = params.get("view");
  const view: View = isView(requestedView) ? requestedView : "all";
  const page = positivePage(params.get("page"));
  const historyKey = `${view}:${page}`;
  const [detailState, setDetailState] = useState<{
    id: string;
    detail: ExecutionDetail | null;
    error: string | null;
  }>({ id: "", detail: null, error: null });
  const [busy, setBusy] = useState(false);
  const [starting, setStarting] = useState(false);
  const [startError, setStartError] = useState<string | null>(null);
  const [historyState, setHistoryState] = useState<{
    key: string;
    data: ExecutionPage | null;
    error: string | null;
  }>({ key: "", data: null, error: null });
  const history = historyState.key === historyKey ? historyState.data : null;
  const historyError = historyState.key === historyKey ? historyState.error : null;
  const historyLoading = historyState.key !== historyKey;
  const detail = detailState.id === selectedID ? detailState.detail : null;
  const detailError =
    detailState.id === selectedID && detailState.error ? { id: detailState.id, message: detailState.error } : null;
  const executions = useMemo(() => executionContext(history, dashboard), [dashboard, history]);

  const closeDetail = useCallback((): void => navigate(historyURL(view, page)), [page, view]);
  const selectExecution = useCallback((id: string): void => navigate(historyURL(view, page, id)), [page, view]);
  const executionHref = useCallback(
    (id: string, asExpanded: boolean): string => {
      const query = new URLSearchParams({ view });
      if (page > 1) query.set("page", String(page));
      return asExpanded ? `/workflows/runs/${encodeURIComponent(id)}?${query}` : historyURL(view, page, id);
    },
    [page, view],
  );

  useEffect(() => {
    const controller = new AbortController();
    const load = (): void => {
      void getExecutionPage(view, page, controller.signal)
        .then((data) => setHistoryState({ key: historyKey, data, error: null }))
        .catch((error: unknown) => {
          if (!(error instanceof DOMException && error.name === "AbortError"))
            setHistoryState({
              key: historyKey,
              data: null,
              error: error instanceof Error ? error.message : "Execution history could not be loaded.",
            });
        });
    };
    load();
    const interval = window.setInterval(load, 60_000);
    return (): void => {
      controller.abort();
      window.clearInterval(interval);
    };
  }, [historyKey, page, view]);

  useEffect(() => {
    if (!selectedID) return (): void => {};
    const controller = new AbortController();
    void getExecution(selectedID, controller.signal)
      .then((result) => setDetailState({ id: selectedID, detail: result, error: null }))
      .catch((error: unknown) => {
        if (!(error instanceof DOMException && error.name === "AbortError"))
          setDetailState({
            id: selectedID,
            detail: null,
            error: error instanceof Error ? error.message : "Execution details could not be loaded.",
          });
      });
    return (): void => controller.abort();
  }, [selectedID]);

  useEffect(() => {
    if (!selectedID || expanded) return (): void => {};
    const closeOnEscape = (event: KeyboardEvent): void => {
      if (event.key === "Escape") closeDetail();
    };
    window.addEventListener("keydown", closeOnEscape);
    return (): void => window.removeEventListener("keydown", closeOnEscape);
  }, [closeDetail, expanded, selectedID]);

  const cancel = async (): Promise<void> => {
    if (!detail || !dashboard?.csrf_token) return;
    setBusy(true);
    try {
      await cancelExecution(detail.id, dashboard.csrf_token);
      onChanged();
    } catch (error) {
      setDetailState({
        id: detail.id,
        detail,
        error: error instanceof Error ? error.message : "Cancellation failed.",
      });
    } finally {
      setBusy(false);
    }
  };

  const startRun = async (): Promise<void> => {
    if (!dashboard?.csrf_token) return;
    setStarting(true);
    setStartError(null);
    try {
      const executionID = await startDiscoveryRun(dashboard.csrf_token);
      onChanged();
      navigate(historyURL("all", 1, executionID));
    } catch (error) {
      setStartError(error instanceof Error ? error.message : "Run request failed.");
    } finally {
      setStarting(false);
    }
  };

  const rerun = async (): Promise<void> => {
    if (!detail || !dashboard?.csrf_token) return;
    setBusy(true);
    try {
      const executionID = await rerunGitHubWorkflow(detail.id, dashboard.csrf_token);
      onChanged();
      selectExecution(executionID);
    } catch (error) {
      setDetailState({
        id: detail.id,
        detail,
        error: error instanceof Error ? error.message : "GitHub workflow rerun failed.",
      });
    } finally {
      setBusy(false);
    }
  };

  const tabs = {
    key: "workflow-views",
    label: "Snapforge run status",
    items: views.map((item) => ({
      key: item,
      label: item === "in-flight" ? "In flight" : item[0].toUpperCase() + item.slice(1),
      url: historyURL(item, 1),
    })),
  };
  let historyContent: React.JSX.Element | null = null;
  if (historyLoading) {
    historyContent = (
      <div className="loading-state" role="status">
        <span className="loading-indicator" aria-hidden="true" />
        <span>Loading durable parent runs</span>
      </div>
    );
  } else if (history) {
    historyContent = (
      <>
        <RunHistory
          actions={dashboard?.action_items ?? []}
          data={history}
          selectedID={selectedID}
          onSelect={selectExecution}
        />
        {history.runs.length === 0 && (
          <div className="empty-state compact-empty">
            <h3>No {view} parent runs</h3>
            <p>Choose another status to inspect the execution history.</p>
          </div>
        )}
        {(history.has_previous || history.has_next) && (
          <nav className="run-pagination" aria-label="Run history pages">
            {history.has_previous ? (
              <AppLink href={historyURL(view, page - 1)}>Previous</AppLink>
            ) : (
              <span aria-disabled="true">Previous</span>
            )}
            <span>Page {history.page}</span>
            {history.has_next ? (
              <AppLink href={historyURL(view, page + 1)}>Next</AppLink>
            ) : (
              <span aria-disabled="true">Next</span>
            )}
          </nav>
        )}
      </>
    );
  }
  return (
    <section
      className={`workflows-page${expanded ? " workflows-page--expanded" : ""}`}
      aria-labelledby={expanded ? undefined : "workflow-list-heading"}
    >
      <div className="workflows-index">
        <div className="workflow-run-control">
          <div>
            <span className="eyebrow">Manual discovery</span>
            <p>Refresh the inventory and scan every discovered repository now.</p>
          </div>
          <Button
            importance="primary"
            anticipation="constructive"
            disabled={!dashboard?.csrf_token}
            loading={starting}
            onClick={() => void startRun()}
          >
            Run now
          </Button>
        </div>
        {startError && (
          <div className="notification negative" role="alert">
            <strong>Run could not be started</strong>
            <span>{startError}</span>
          </div>
        )}
        {history?.latest && (
          <LatestRunSummary actions={dashboard?.action_items ?? []} run={history.latest} onSelect={selectExecution} />
        )}
        <Tabs
          aria-label="Filter Snapforge runs by status"
          className="workflow-tabs"
          currentUrl={historyURL(view, 1)}
          LinkComponent={AppLink}
          navigationRoot={tabs}
        />
        {historyError && (
          <div className="notification negative" role="alert">
            <strong>Run history unavailable</strong>
            <span>{historyError}</span>
          </div>
        )}
        {historyContent}
      </div>
      {selectedID && (
        <ExecutionDetailView
          actions={dashboard?.action_items ?? []}
          busy={busy}
          classifications={dashboard?.classification_history ?? []}
          detail={detail}
          error={detailError}
          executions={executions}
          expanded={expanded}
          executionHref={executionHref}
          findings={dashboard?.findings ?? []}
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

export default WorkflowsPage;
