import { AppLink, openHistoryRow } from "@monitor/app/router";
import { GitHubLink } from "@monitor/components/github-link";
import type { Dashboard, PendingSnapshotAction, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { attemptURL } from "@monitor/lib/github-run";
import { dashboardDetailURL } from "@monitor/views/dashboard/lib/dashboard-detail-url";
import { latestActionsRunURL } from "@monitor/views/workflows/lib/operation-graph";
import { operationTitle } from "@monitor/views/workflows/lib/operation-presentation";

const sourceLabel = (action: PendingSnapshotAction): string => {
  switch (action.kind) {
    case "enable-workflow":
      return "View workflow on GitHub";
    case "notify":
      return action.effect?.issue_kind === "pull-request" ? "View pull request on GitHub" : "View issue on GitHub";
    case "cancel":
      return "View running workflow on GitHub";
    default:
      return "View failed GitHub run";
  }
};

const detailLabel = (operation: SnapshotOperation, proposal: boolean): string => {
  if (operation.kind === "repair" && proposal) return "Review repair proposal";

  return `View ${operationTitle(operation).toLowerCase()} details`;
};

export const PendingRepairLinks = ({
  child,
  cardID,
}: {
  child: SnapshotOperation;
  cardID: string;
}): React.JSX.Element => {
  const run = latestActionsRunURL(child);

  return (
    <div className="action-card__meta">
      <span>Waiting for logs and patches.</span>
      <AppLink className="app-link" followHref={openHistoryRow} href={dashboardDetailURL(cardID, child.id)}>
        View pending repair
      </AppLink>
      {run && <GitHubLink url={run}>Open pending workflow run</GitHubLink>}
    </div>
  );
};

export const DecisionLinks = ({
  dashboard,
  action,
  parent,
  requestID,
  child,
}: {
  dashboard: Dashboard;
  action: PendingSnapshotAction;
  parent?: SnapshotOperation;
  requestID?: string;
  child?: SnapshotOperation;
}): React.JSX.Element => {
  const operations = dashboard.operations;

  const finding = dashboard.findings.find(
    (item) => item.id === action.finding_id && item.repository === action.repository,
  );

  const run = action.effect?.run;

  const sourceURL =
    action.review?.failure_url ??
    finding?.source_url ??
    action.effect?.workflow_url ??
    (run && run.repository === action.repository ? attemptURL(run.repository, run.run_id, run.run_attempt) : undefined);

  const apply =
    requestID &&
    operations.find(
      (item) =>
        item.kind === "apply" &&
        item.request_id === requestID &&
        item.intent?.subject_id === action.id &&
        item.intent.expected_binding === action.binding_hash,
    );

  const proposal = action.kind === "proposal-approval";
  const repair = proposal && parent?.kind === "repair" ? parent : undefined;
  const runURL = repair && latestActionsRunURL(repair);

  return (
    <>
      <div className="action-card__meta">
        {sourceURL && <GitHubLink url={sourceURL}>{sourceLabel(action)}</GitHubLink>}
        {apply && (
          <AppLink className="app-link" followHref={openHistoryRow} href={dashboardDetailURL(action.id, apply.id)}>
            {action.kind === "enable-workflow" ? "View re-enable attempt" : "View action result"}
          </AppLink>
        )}
        {parent && (proposal || !apply) && (
          <AppLink className="app-link" followHref={openHistoryRow} href={dashboardDetailURL(action.id, parent.id)}>
            {detailLabel(parent, proposal)}
          </AppLink>
        )}
        {runURL && <GitHubLink url={runURL}>Open repair workflow run</GitHubLink>}
      </div>
      {child?.kind === "repair" && <PendingRepairLinks child={child} cardID={action.id} />}
    </>
  );
};
