import { Button, Chip, Tabs } from "@canonical/react-ds-global";
import { useCallback, useEffect, useMemo, useState } from "react";

import { AppLink, navigate, useLocation } from "@monitor/app/router";
import { cancelExecution } from "@monitor/lib/dashboard-action";
import type { Dashboard, Execution, ExecutionDetail } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { getExecution } from "@monitor/lib/get-execution";
import { describeExecution, describeStep } from "@monitor/views/workflows/execution-descriptions";

type View = "in-flight" | "failed" | "completed" | "cancelled" | "all";
const views: View[] = ["in-flight", "failed", "completed", "cancelled", "all"];
const isInFlight = (status: Execution["status"]): boolean => ["queued", "running", "retrying"].includes(status);
const includesView = (item: Execution, view: View): boolean => {
  if (view === "all") return true;
  if (view === "in-flight") return isInFlight(item.status);
  if (view === "completed") return item.status === "succeeded";
  return item.status === view;
};
const criticality = (status: Execution["status"]): "success" | "error" | "warning" | "information" => {
  if (status === "failed") return "error";
  if (status === "succeeded") return "success";
  if (status === "retrying") return "warning";
  return "information";
};
const isView = (value: string | null): value is View => value !== null && views.some((view) => view === value);

const WorkflowsPage = ({
  dashboard,
  onChanged,
}: {
  dashboard: Dashboard | null;
  onChanged: () => void;
}): React.JSX.Element => {
  const location = useLocation();
  const params = new URLSearchParams(location.search);
  const selectedID = params.get("execution");
  const requestedView = params.get("view");
  const view: View = isView(requestedView) ? requestedView : "in-flight";
  const [detail, setDetail] = useState<ExecutionDetail | null>(null);
  const [detailError, setDetailError] = useState<{ id: string; message: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const executions = useMemo(
    () => (dashboard?.executions ?? []).filter((item) => includesView(item, view)),
    [dashboard, view],
  );

  const closeDetail = useCallback((): void => navigate(`/workflows?view=${view}`), [view]);

  useEffect(() => {
    if (!selectedID) {
      return (): void => {};
    }
    const controller = new AbortController();
    void getExecution(selectedID, controller.signal)
      .then(setDetail)
      .catch((error: unknown) => {
        if (!(error instanceof DOMException && error.name === "AbortError"))
          setDetailError({
            id: selectedID,
            message: error instanceof Error ? error.message : "Execution details could not be loaded.",
          });
      });
    return (): void => controller.abort();
  }, [selectedID]);

  useEffect(() => {
    if (!selectedID) return (): void => {};
    const closeOnEscape = (event: KeyboardEvent): void => {
      if (event.key === "Escape") closeDetail();
    };
    window.addEventListener("keydown", closeOnEscape);
    return (): void => window.removeEventListener("keydown", closeOnEscape);
  }, [closeDetail, selectedID]);

  const cancel = async (): Promise<void> => {
    if (!detail || !dashboard?.csrf_token) return;
    setBusy(true);
    try {
      await cancelExecution(detail.id, dashboard.csrf_token);
      onChanged();
    } catch (error) {
      setDetailError({ id: detail.id, message: error instanceof Error ? error.message : "Cancellation failed." });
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
      url: `/workflows?view=${item}`,
    })),
  };
  return (
    <section className="workflows-page" aria-labelledby="workflow-list-heading">
      <div className="section-heading">
        <div>
          <span className="eyebrow">DBOS execution journal</span>
          <h2 id="workflow-list-heading">Run history</h2>
        </div>
        <a className="section-link" href="https://console.dbos.dev" target="_blank" rel="noreferrer">
          Open DBOS Console ↗
        </a>
      </div>
      <p className="section-intro">
        The native view is safe for routine operation. DBOS Console provides deeper management when this deployment is
        connected to DBOS Conductor.
      </p>
      <Tabs
        aria-label="Filter Snapforge runs by status"
        className="workflow-tabs"
        currentUrl={`/workflows?view=${view}`}
        LinkComponent={AppLink}
        navigationRoot={tabs}
      />
      <div className="workflow-layout">
        <div className="workflow-table-shell">
          <table className="monitor-table workflow-table">
            <thead>
              <tr>
                <th>Repository</th>
                <th>Work</th>
                <th>Status</th>
                <th>Updated</th>
                <th>Attempts</th>
              </tr>
            </thead>
            <tbody>
              {executions.map((item) => (
                <tr
                  className={item.id === selectedID ? "is-selected" : undefined}
                  key={item.id}
                  onClick={() => navigate(`/workflows?view=${view}&execution=${encodeURIComponent(item.id)}`)}
                  onKeyDown={(event) => {
                    if (event.key === "Enter" || event.key === " ") {
                      event.preventDefault();
                      navigate(`/workflows?view=${view}&execution=${encodeURIComponent(item.id)}`);
                    }
                  }}
                  tabIndex={0}
                >
                  <td data-heading="Repository">
                    <strong>{item.repository || "Harness"}</strong>
                  </td>
                  <td data-heading="Work">
                    <div className="workflow-work-cell">
                      <strong>{describeExecution(item.kind).title}</strong>
                      <span>{describeExecution(item.kind).description}</span>
                      <small>{item.id}</small>
                    </div>
                  </td>
                  <td data-heading="Status">
                    <Chip criticality={criticality(item.status)} value={item.status} />
                  </td>
                  <td data-heading="Updated">{relativeTime(item.updated_at)}</td>
                  <td data-heading="Attempts">{item.attempts}</td>
                </tr>
              ))}
            </tbody>
          </table>
          {executions.length === 0 && (
            <div className="empty-state compact-empty">
              <h3>No {view} runs</h3>
              <p>Choose another status to inspect the journal.</p>
            </div>
          )}
        </div>
        {selectedID && (
          <div className="workflow-detail-layer">
            <aside aria-labelledby="workflow-detail-title" className="workflow-detail" role="dialog">
              <header className="workflow-detail__header">
                <div>
                  <span className="eyebrow">
                    {detail?.id === selectedID ? detail.repository || "Harness" : "Snapforge run"}
                  </span>
                  <h3 id="workflow-detail-title">
                    {detail?.id === selectedID ? describeExecution(detail.kind).title : "Execution details"}
                  </h3>
                </div>
                <button
                  className="detail-close"
                  type="button"
                  onClick={closeDetail}
                  aria-label="Close execution details"
                >
                  ×
                </button>
              </header>
              <div className="workflow-detail__body">
                {detailError?.id === selectedID && (
                  <div className="notification negative" role="alert">
                    {detailError.message}
                  </div>
                )}
                {detail?.id !== selectedID && detailError?.id !== selectedID && (
                  <div className="loading-state">
                    <span className="loading-indicator" /> Loading execution
                  </div>
                )}
                {detail?.id === selectedID && (
                  <>
                    <Chip criticality={criticality(detail.status)} value={detail.status} />
                    <dl className="detail-metadata">
                      <div>
                        <dt>DBOS workflow</dt>
                        <dd>{detail.workflow_name}</dd>
                      </div>
                      <div>
                        <dt>Attempts</dt>
                        <dd>{detail.attempts}</dd>
                      </div>
                      <div>
                        <dt>Started</dt>
                        <dd>{relativeTime(detail.started_at)}</dd>
                      </div>
                      <div>
                        <dt>Updated</dt>
                        <dd>{relativeTime(detail.updated_at)}</dd>
                      </div>
                      {detail.queue && (
                        <div>
                          <dt>Queue</dt>
                          <dd>{detail.queue}</dd>
                        </div>
                      )}
                      {detail.parent_id && (
                        <div>
                          <dt>Parent</dt>
                          <dd>
                            <button
                              className="inline-link"
                              onClick={() =>
                                navigate(`/workflows?view=all&execution=${encodeURIComponent(detail.parent_id ?? "")}`)
                              }
                            >
                              {detail.parent_id}
                            </button>
                          </dd>
                        </div>
                      )}
                    </dl>
                    {detail.error && (
                      <div className="execution-error">
                        <strong>Execution failed</strong>
                        <pre>{detail.error}</pre>
                      </div>
                    )}
                    {isInFlight(detail.status) && (
                      <Button
                        importance="secondary"
                        anticipation="caution"
                        loading={busy}
                        onClick={() => void cancel()}
                      >
                        Cancel run and children
                      </Button>
                    )}
                    <h4>Durable steps</h4>
                    <p className="step-list-intro">
                      DBOS checkpoints each step so completed work is not repeated after a restart. Structured results
                      can be expanded below; large logs and build artifacts remain external references.
                    </p>
                    <ol className="step-list">
                      {detail.steps.map((step) => {
                        const presentation = describeStep(step.name);
                        return (
                          <li className={step.error ? "step-list__failed" : ""} key={step.id}>
                            <span>{step.id}</span>
                            <div>
                              <strong>{presentation.title}</strong>
                              <p>{presentation.description}</p>
                              <small>
                                {step.name} ·{" "}
                                {step.completed_at ? `Completed ${relativeTime(step.completed_at)}` : "In progress"}
                              </small>
                              {step.error && <pre>{step.error}</pre>}
                              {step.output !== undefined && (
                                <details className="step-result">
                                  <summary>View JSON result</summary>
                                  <pre>{JSON.stringify(step.output, null, 2)}</pre>
                                </details>
                              )}
                              {step.child_execution_id && (
                                <button
                                  className="inline-link"
                                  onClick={() =>
                                    navigate(
                                      `/workflows?view=all&execution=${encodeURIComponent(step.child_execution_id ?? "")}`,
                                    )
                                  }
                                >
                                  Open child run
                                </button>
                              )}
                            </div>
                          </li>
                        );
                      })}
                    </ol>
                  </>
                )}
              </div>
            </aside>
          </div>
        )}
      </div>
    </section>
  );
};

export default WorkflowsPage;
