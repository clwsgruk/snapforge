import { Button } from "@canonical/react-ds-global";

import { AppLink, navigate } from "@monitor/app/router";
import { EmptyState } from "@monitor/components/empty-state";
import { StatusIndicator } from "@monitor/components/status-indicator";
import type { Dashboard, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { DecisionCard } from "@monitor/views/dashboard/components/decision-card";
import { PendingActionCard } from "@monitor/views/dashboard/components/pending-action-card";
import { controlFor, outcomeFor, type DecisionRequests } from "@monitor/views/dashboard/hooks/use-decision-requests";
import { dashboardDetailURL } from "@monitor/views/dashboard/lib/dashboard-detail-url";

type SnapshotDecisionsProps = { dashboard: Dashboard; requests: DecisionRequests; expanded: string | null };

const isUnresolvedChild = (item: SnapshotOperation): boolean => {
  if (item.kind === "repair") return item.status === "pending" && item.phases.length === 0;

  // Only the operator's own apply reservation can be resumed from a decision card.
  if (item.kind !== "apply" || !item.intent || item.id !== `op-apply-${item.request_id}`) return false;

  return !item.outcome || ["outcome-unknown", "timed-out", "interrupted", "cancelled"].includes(item.outcome);
};

const RetryCard = ({
  dashboard,
  requests,
  operation,
  pendingRequest,
  expanded,
  onToggle,
}: {
  dashboard: Dashboard;
  requests: DecisionRequests;
  operation: SnapshotOperation;
  pendingRequest?: string;
  expanded: boolean;
  onToggle: () => void;
}): React.JSX.Element => {
  const { submissions, busy, send } = requests;
  const controls = dashboard.allowed_controls;
  const submission = submissions[operation.id];
  const outcome = outcomeFor(dashboard.operations ?? [], submission?.requestID);
  const control = controlFor(controls, "retry", operation.id);

  return (
    <DecisionCard
      id={operation.id}
      repository={operation.subject?.repository}
      title={operation.label}
      label="Repair retry"
      expanded={expanded}
      onToggle={onToggle}
    >
      <p>{operation.reason ?? "The recorded repair is eligible for an operator retry."}</p>
      <Button
        importance="secondary"
        disabled={
          !dashboard.mutations_enabled ||
          !dashboard.csrf_token ||
          !control?.enabled ||
          Boolean(submission) ||
          busy.has(operation.id)
        }
        onClick={() => void send("retry", operation.id, "")}
      >
        Retry repair with a fresh budget
      </Button>
      {pendingRequest && (
        <Button
          importance="secondary"
          disabled={!dashboard.mutations_enabled || !dashboard.csrf_token || busy.has(operation.id)}
          onClick={() => void send("retry", operation.id, "", { resume: pendingRequest })}
        >
          Resume repair dispatch
        </Button>
      )}
      {submission && (
        <p className="control-help" role="status">
          {outcome ? `${outcome.label} · ${outcome.request_id}` : `Submitted · retry · ${submission.requestID}`}
        </p>
      )}
      <AppLink className="app-link" href={dashboardDetailURL(operation.id, operation.id)}>
        Inspect the failed repair
      </AppLink>
    </DecisionCard>
  );
};

const decisionQueue = (
  dashboard: Dashboard,
  submissions: DecisionRequests["submissions"],
): {
  actions: Dashboard["pending_actions"];
  unresolved: Map<string | undefined, SnapshotOperation>;
  retryOperations: SnapshotOperation[];
  pendingRetries: Map<string | undefined, string | undefined>;
} => {
  const controls = dashboard.allowed_controls ?? [];
  const operations = dashboard.operations ?? [];

  const unresolved = new Map(
    operations.filter((item) => item.request_id && isUnresolvedChild(item)).map((item) => [item.request_id, item]),
  );

  const actions = (dashboard.pending_actions ?? []).filter(
    (action) =>
      action.state === "pending" ||
      action.state === "submitted" ||
      action.state === "approved" ||
      unresolved.has(action.request_id) ||
      Boolean(submissions[action.id]),
  );

  const pendingRetries = new Map(
    operations
      .filter(
        (item) => item.kind === "decision" && item.outcome === "retry-requested" && unresolved.has(item.request_id),
      )
      .map((item) => [item.intent?.subject_id, item.request_id]),
  );

  const retryOperations = operations.filter(
    (operation) =>
      operation.kind === "repair" &&
      (controlFor(controls, "retry", operation.id) ||
        Boolean(submissions[operation.id]) ||
        pendingRetries.has(operation.id)),
  );

  return { actions, unresolved, retryOperations, pendingRetries };
};

export const SnapshotDecisions = ({ dashboard, requests, expanded }: SnapshotDecisionsProps): React.JSX.Element => {
  const { error, submissions } = requests;

  const toggle = (id: string): void => navigate(dashboardDetailURL(expanded === id ? null : id));
  const { actions, unresolved, retryOperations, pendingRetries } = decisionQueue(dashboard, submissions);
  const count = actions.length + retryOperations.length;

  return (
    <section className="attention-panel snapshot-actions" aria-labelledby="snapshot-actions-heading">
      <div className="section-heading">
        <div>
          <span className="eyebrow">Operator queue</span>
          <h2 id="snapshot-actions-heading">Pending decisions</h2>
        </div>
        <StatusIndicator tone={count > 0 ? "warning" : "success"} label={`${count} pending`} />
      </div>
      {!dashboard.mutations_enabled && (
        <p className="control-help">Snapshot actions require a fresh, trusted snapshot.</p>
      )}
      {error && (
        <div className="notification negative" role="alert">
          {error.message}
        </div>
      )}
      <div className="snapshot-action-list">
        {actions.map((action) => (
          <PendingActionCard
            key={action.id}
            action={action}
            dashboard={dashboard}
            requests={requests}
            expanded={expanded === action.id}
            onToggle={() => toggle(action.id)}
            child={unresolved.get(action.request_id)}
          />
        ))}
        {retryOperations.map((operation) => (
          <RetryCard
            key={operation.id}
            operation={operation}
            dashboard={dashboard}
            requests={requests}
            expanded={expanded === operation.id}
            onToggle={() => toggle(operation.id)}
            pendingRequest={pendingRetries.get(operation.id)}
          />
        ))}
        {count === 0 && <EmptyState>No decisions pending.</EmptyState>}
      </div>
    </section>
  );
};
