import type { Dashboard, PendingSnapshotAction, Workflow } from "@monitor/lib/dashboard-types";
import { positiveInteger } from "@monitor/lib/github-run";
import type { DecisionRequests } from "@monitor/views/dashboard/hooks/use-decision-requests";

export const workflowEnableAction = (dashboard: Dashboard, workflow: Workflow): PendingSnapshotAction | undefined => {
  if (workflow.state !== "disabled_inactivity" || !positiveInteger(workflow.id) || !workflow.html_url) return undefined;

  return dashboard.pending_actions.find(
    (action) =>
      action.kind === "enable-workflow" &&
      action.repository === workflow.repo &&
      action.effect?.workflow_id === workflow.id &&
      action.effect?.workflow_url === workflow.html_url &&
      dashboard.findings.some(
        (finding) =>
          finding.id === action.finding_id &&
          finding.repository === workflow.repo &&
          finding.kind === "workflow-inactivity" &&
          finding.status === "open" &&
          finding.source_url === workflow.html_url,
      ),
  );
};

// A confirmed enable newer than the disabled observation removes the row.
export const disabledWorkflowStatus = (
  dashboard: Dashboard,
  action?: PendingSnapshotAction,
  submittedID?: string,
): string | undefined => {
  if (!action) return "No recorded re-enable";

  const requestID = submittedID ?? action.request_id;

  if (!requestID) return "No";

  const matching = dashboard.operations.filter(
    (op) =>
      op.request_id === requestID &&
      op.subject?.repository === action.repository &&
      op.subject.finding_id === action.finding_id &&
      op.subject.action_id === action.id &&
      op.intent?.action === "enable-workflow" &&
      op.intent.subject_id === action.id &&
      op.intent.expected_binding === action.binding_hash,
  );

  const apply = matching.find((op) => op.kind === "apply");

  if (apply?.status === "succeeded" && (apply.outcome === "completed" || apply.outcome === "already-applied")) {
    if (!dashboard.trusted) return "Unconfirmed";

    const confirmation = apply.receipts?.find(
      (receipt) =>
        receipt.effect === "enable-workflow" &&
        positiveInteger(receipt.workflow_id) &&
        Boolean(receipt.url) &&
        receipt.repository === action.repository &&
        receipt.workflow_id === action.effect?.workflow_id &&
        receipt.url === action.effect.workflow_url,
    );

    if (!confirmation) return "Unconfirmed";

    const observedAt = dashboard.findings.find((finding) => finding.id === action.finding_id)?.last_seen_at;
    const observed = Date.parse(observedAt ?? "");
    const confirmed = Date.parse(confirmation.recorded_at);

    if (!Number.isFinite(observed) || !Number.isFinite(confirmed) || observed === confirmed) return "Unconfirmed";

    return confirmed > observed ? undefined : "No · observed disabled again";
  }

  if (apply?.outcome === "skipped-no-write-credential") return "No · skipped (no write credential)";

  const result = apply ?? matching.find((op) => op.kind === "decision");

  if (result && (result.status === "skipped" || result.outcome === "expired" || result.outcome === "stale-binding"))
    return `No · ${result.label}`;

  const inFlight = result?.status === "pending" || result?.status === "running";

  if (result && !inFlight && result.outcome !== "approved") return `Unconfirmed · ${result.label}`;

  const awaitingConfirmation = action.state === "approved" || action.state === "submitted";

  if (result || submittedID || awaitingConfirmation) return "Pending confirmation";

  return "Unconfirmed";
};

export type DisabledWorkflowRow = { workflow: Workflow; reenabled: string };

export const disabledWorkflowRows = (
  dashboard: Dashboard,
  submissions: DecisionRequests["submissions"],
): DisabledWorkflowRow[] =>
  dashboard.disabled_workflows.flatMap((workflow) => {
    const action = workflowEnableAction(dashboard, workflow);
    const reenabled = disabledWorkflowStatus(dashboard, action, action && submissions[action.id]?.requestID);

    return reenabled === undefined ? [] : [{ workflow, reenabled }];
  });
