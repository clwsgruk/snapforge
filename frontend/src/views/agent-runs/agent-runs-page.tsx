import { Tabs } from "@canonical/react-ds-global";
import { useMemo } from "react";

import { AppLink, navigate, useLocation } from "@monitor/app/router";
import { EmptyTableRow } from "@monitor/components/empty-state";
import { HistoryDetail } from "@monitor/components/history-detail";
import { TableDetailButton } from "@monitor/components/table-detail-button";
import { TablePagination } from "@monitor/components/table-pagination";
import { TableSurface } from "@monitor/components/table-surface";
import type { Dashboard } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { paginate, positivePage, type ResultPage } from "@monitor/lib/pagination";
import { newestOperations } from "@monitor/views/workflows/lib/operation-graph";

import { sessionsFor, type AgentRun } from "./agent-run";
import { AgentSessionDetail } from "./agent-session-detail";

const runsURL = (kind: string, page = 1, run?: string, expanded = false): string => {
  const query = new URLSearchParams();

  if (kind !== "all") query.set("kind", kind);

  if (page > 1) query.set("page", String(page));

  if (run) query.set("run", run);

  if (expanded) query.set("expanded", "1");

  return query.size ? `/agent-runs?${query}` : "/agent-runs";
};

const tabs = {
  key: "agent-run-kinds",
  label: "Agent run type",
  items: [
    { key: "all", label: "All", url: runsURL("all") },
    { key: "classify", label: "Classification", url: runsURL("classify") },
    { key: "repair", label: "Repair", url: runsURL("repair") },
  ],
};

const AgentRunTable = ({
  results,
  id,
  kind,
}: {
  results: ResultPage<AgentRun>;
  id: string | null;
  kind: string;
}): React.JSX.Element => {
  const { rows, total, pageCount, page } = results;
  const count = `${total} agent ${total === 1 ? "run" : "runs"}`;

  return (
    <>
      <TableSurface>
        <table
          id="agent-run-results"
          tabIndex={-1}
          className="monitor-table monitor-table--stacked"
          aria-label="Agent runs"
        >
          <thead>
            <tr>
              <th>Agent run</th>
              <th>Repository</th>
              <th>Operation updated</th>
            </tr>
          </thead>
          <tbody>
            {rows.length === 0 && <EmptyTableRow columns={3}>No agent runs recorded for this view.</EmptyTableRow>}
            {rows.map((run) => (
              <tr
                key={run.id}
                className={`detail-row${id === run.id ? " is-selected" : ""}`}
                onClick={(event) => {
                  event.currentTarget.querySelector("button")?.focus();
                  navigate(runsURL(kind, page, run.id));
                }}
              >
                <td>
                  <TableDetailButton aria-label={`Open ${run.title} for ${run.repository}`}>
                    {run.title}
                  </TableDetailButton>
                </td>
                <td>{run.repository}</td>
                <td>
                  <time dateTime={run.updated} title={run.updated}>
                    {relativeTime(run.updated)}
                  </time>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableSurface>
      {pageCount > 1 ? (
        <TablePagination
          label="Agent run pages"
          resultsId="agent-run-results"
          page={page}
          pageCount={pageCount}
          onPageChange={(next) => navigate(runsURL(kind, next))}
          summary={count}
        />
      ) : (
        <p className="history-count muted">{count}</p>
      )}
    </>
  );
};

const AgentRunsPage = ({ dashboard }: { dashboard: Dashboard | null }): React.JSX.Element => {
  const { search } = useLocation();
  const params = new URLSearchParams(search);
  const filter = params.get("kind");
  const kind = filter === "classify" || filter === "repair" ? filter : "all";
  const id = params.get("run");
  const expanded = Boolean(id) && params.get("expanded") === "1";

  const runs = useMemo(
    () => newestOperations(dashboard?.operations ?? []).flatMap(sessionsFor),
    [dashboard?.operations],
  );

  const selected = runs.find((run) => run.id === id);

  const results = paginate(
    runs.filter((run) => kind === "all" || run.kind === kind),
    positivePage(params.get("page")),
    25,
  );

  const { page } = results;

  return (
    <div className="history-page">
      {!expanded && (
        <>
          <Tabs
            aria-label="Filter agent runs by type"
            className="history-tabs"
            currentUrl={runsURL(kind)}
            navigationRoot={tabs}
            LinkComponent={AppLink}
          />
          <AgentRunTable results={results} id={id} kind={kind} />
        </>
      )}
      {id && (
        <HistoryDetail
          selectedID={id}
          expanded={expanded}
          context={selected?.repository ?? "Agent Runs"}
          title={selected?.title ?? "Agent run details"}
          indexLabel="agent runs"
          closeLabel="Close agent run details"
          modeHref={runsURL(kind, page, id, !expanded)}
          onClose={() => navigate(runsURL(kind, page))}
        >
          {selected && dashboard ? (
            <AgentSessionDetail
              key={`${id}/${dashboard.data_sha}`}
              operation={selected.operation}
              file={selected.file}
              prompt={selected.prompt}
              revision={dashboard.data_sha}
            />
          ) : (
            <p role="alert">This agent run is unavailable in this snapshot.</p>
          )}
        </HistoryDetail>
      )}
    </div>
  );
};

export default AgentRunsPage;
