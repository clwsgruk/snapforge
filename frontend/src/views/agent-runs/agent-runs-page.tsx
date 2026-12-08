import { useMemo } from "react";

import { AppLink, navigate, openHistoryRow, closeHistory, returnToDetail, useLocation } from "@monitor/app/router";
import { EmptyTableRow } from "@monitor/components/empty-state";
import { RepositoryFilter } from "@monitor/components/filter-field";
import { HistoryDetail } from "@monitor/components/history-detail";
import { HistoryTable, HistoryRow, HistoryCell } from "@monitor/components/history-table";
import { HistoryToolbar } from "@monitor/components/history-toolbar";
import { StatusIndicator } from "@monitor/components/status-indicator";
import { TablePagination } from "@monitor/components/table-pagination";
import type { Dashboard } from "@monitor/lib/dashboard-types";
import { paginate, positivePage, type ResultPage } from "@monitor/lib/pagination";
import { repositoryName } from "@monitor/lib/repository";
import { newestOperations } from "@monitor/views/workflows/lib/operation-graph";
import { humanize } from "@monitor/views/workflows/lib/operation-presentation";
import { OperationDetailView } from "@monitor/views/workflows/operation-detail";

import { runKindLabel, sessionsFor, type AgentRun } from "./agent-run";
import { AgentSessionDetail, useAgentSession } from "./agent-session-detail";

type RunFilters = { kind: string; repository: string };

const runsURL = (
  { kind, repository }: RunFilters,
  page = 1,
  run?: string,
  expanded = false,
  operation?: string,
): string => {
  const query = new URLSearchParams();

  if (kind !== "all") query.set("kind", kind);

  if (repository) query.set("repository", repository);

  if (page > 1) query.set("page", String(page));

  if (run) query.set("run", run);

  if (operation) query.set("operation", operation);

  if (expanded) query.set("expanded", "1");

  return query.size ? `/agent-runs?${query}` : "/agent-runs";
};

const tabs = [
  { key: "all", label: "All" },
  { key: "classify", label: "Classification" },
  { key: "repair", label: "Repair" },
];

const AgentRunTable = ({
  results,
  id,
  filters,
}: {
  results: ResultPage<AgentRun>;
  id: string | null;
  filters: RunFilters;
}): React.JSX.Element => {
  const { rows, total, pageCount, page } = results;
  const count = `${total} agent ${total === 1 ? "run" : "runs"}`;

  return (
    <>
      <HistoryTable
        id="agent-run-results"
        label="Agent runs"
        columns={["Agent run", "Repository", "Operation updated"]}
      >
        {rows.length === 0 && <EmptyTableRow columns={3}>No agent runs recorded for this view.</EmptyTableRow>}
        {rows.map((run) => (
          <HistoryRow
            key={run.id}
            id={run.id}
            selected={id === run.id}
            title={runKindLabel(run.kind)}
            context={run.context}
            label={`Open ${runKindLabel(run.kind)} · ${run.context} for ${run.repository}`}
            onOpen={() => openHistoryRow(runsURL(filters, page, run.id))}
            timestamp={run.updated}
            timeLabel="Operation updated"
          >
            <HistoryCell label="Repository" secondary={run.repository.includes("/") && run.repository.split("/")[0]}>
              {repositoryName(run.repository) || "Not recorded"}
            </HistoryCell>
          </HistoryRow>
        ))}
      </HistoryTable>
      {total > 0 ? (
        <TablePagination
          label="Agent run pages"
          resultsId="agent-run-results"
          page={page}
          pageCount={pageCount}
          onPageChange={(next) => navigate(runsURL(filters, next))}
          summary={count}
        />
      ) : (
        <p className="history-count muted">{count}</p>
      )}
    </>
  );
};

type RunSelection = {
  results: ResultPage<AgentRun>;
  filters: RunFilters;
  repositories: string[];
  selected?: AgentRun;
  id: string | null;
  expanded: boolean;
  operationID: string | null;
};

const useRunSelection = (dashboard: Dashboard | null): RunSelection => {
  const { search } = useLocation();
  const params = new URLSearchParams(search);
  const filter = params.get("kind");
  const kind = filter === "classify" || filter === "repair" ? filter : "all";
  const repository = params.get("repository") ?? "";
  const id = params.get("run");
  const expanded = Boolean(id) && params.get("expanded") === "1";

  const runs = useMemo(
    () => newestOperations(dashboard?.operations ?? []).flatMap(sessionsFor),
    [dashboard?.operations],
  );

  const selected = runs.find((run) => run.id === id);

  const results = paginate(
    runs.filter((run) => (kind === "all" || run.kind === kind) && (!repository || run.repository === repository)),
    positivePage(params.get("page")),
  );

  return {
    results,
    filters: { kind, repository },
    repositories: runs.map((run) => run.repository),
    selected,
    id,
    expanded,
    operationID: params.get("operation"),
  };
};

const AgentRunsPage = ({ dashboard }: { dashboard: Dashboard | null }): React.JSX.Element => {
  const { results, filters, repositories, selected, id, expanded, operationID } = useRunSelection(dashboard);
  const { page } = results;
  const record = useAgentSession(operationID ? undefined : selected, dashboard?.data_sha);
  const status = record.data?.status;
  const failureTone = status === "retried" ? "warning" : "error";
  const completed = status === "completed" || status === "no-change";
  const operations = dashboard?.operations ?? [];
  const closeDetail = (): void => closeHistory(runsURL(filters, page));

  return (
    <div className="history-page">
      <div hidden={expanded}>
        <HistoryToolbar
          label="Filter agent runs by type"
          tabs={tabs.map((tab) => ({ ...tab, url: runsURL({ ...filters, kind: tab.key }) }))}
          currentUrl={runsURL(filters)}
          activeFilters={Number(Boolean(filters.repository))}
          hidden={expanded}
        >
          <RepositoryFilter
            value={filters.repository}
            options={repositories}
            onChange={(repository) => navigate(runsURL({ ...filters, repository }))}
          />
        </HistoryToolbar>
        <AgentRunTable results={results} id={id} filters={filters} />
      </div>
      {id && operationID && (
        <OperationDetailView
          revision={dashboard?.data_sha}
          controllerRepository={dashboard?.controller_repository}
          operations={operations}
          operation={operations.find((op) => op.id === operationID)}
          selectedID={operationID}
          expanded={expanded}
          indexLabel="agent runs"
          returnRowID={id}
          resultsID="agent-run-results"
          onClose={closeDetail}
          operationHref={(op, full) => runsURL(filters, page, id, full, op)}
        >
          <AppLink className="app-link" followHref={returnToDetail} href={runsURL(filters, page, id)}>
            Return to agent session
          </AppLink>
        </OperationDetailView>
      )}
      {id && !operationID && (
        <HistoryDetail
          kind="agent"
          status={status && <StatusIndicator tone={completed ? "success" : failureTone} label={humanize(status)} />}
          selectedID={id}
          expanded={expanded}
          context={[selected?.repository, selected?.job].filter(Boolean).join(" · ")}
          title={selected?.title ?? "Agent run details"}
          indexLabel="agent runs"
          closeLabel="Close agent run details"
          modeHref={runsURL(filters, page, id, !expanded)}
          returnRowID={id}
          resultsID="agent-run-results"
          onClose={closeDetail}
        >
          {selected && dashboard ? (
            <AgentSessionDetail
              record={record}
              key={`${id}/${dashboard.data_sha}`}
              operationHref={runsURL(filters, page, id, false, selected.operation)}
              operation={operations.find((op) => op.id === selected.operation)}
              run={selected}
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
