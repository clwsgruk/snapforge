import { AppLink, openHistoryRow } from "@monitor/app/router";
import { GitHubLink } from "@monitor/components/github-link";
import { ReceiptEffectLink } from "@monitor/components/receipt-effect-link";
import type { Dashboard, PendingSnapshotAction, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { attemptURL } from "@monitor/lib/github-run";
import { dashboardDetailURL } from "@monitor/views/dashboard/lib/dashboard-detail-url";
import { proposalStagingReceipt } from "@monitor/views/dashboard/lib/operation-effect";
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

export const DecisionLinks = ({
  dashboard,
  action,
  requestID,
}: {
  dashboard: Dashboard;
  action: PendingSnapshotAction;
  requestID?: string;
}): React.JSX.Element => {
  const operations = dashboard.operations;
  const parent = operations.find((item) => item.id === action.operation_id);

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
  const comparison = proposalStagingReceipt(action, parent);

  return (
    <div className="action-card__meta">
      {sourceURL && <GitHubLink url={sourceURL}>{sourceLabel(action)}</GitHubLink>}
      {comparison && <ReceiptEffectLink receipt={comparison} />}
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
    </div>
  );
};
