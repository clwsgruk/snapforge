import { Button } from "@canonical/react-ds-global";
import { useRef, useState } from "react";

import { AppLink } from "@monitor/app/router";
import { EmptyState } from "@monitor/components/empty-state";
import { StatusIndicator } from "@monitor/components/status-indicator";
import type {
  Dashboard,
  OperatorControlAction,
  PendingSnapshotAction,
  SnapshotControl,
  SnapshotOperation,
} from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { newActionRequestID, submitAction, type OperatorAction } from "@monitor/lib/submit-action";
import { DecisionCard } from "@monitor/views/dashboard/components/decision-card";
import { ExternalLink } from "@monitor/views/dashboard/components/external-link";
import { pullRequestEffectURL } from "@monitor/views/dashboard/lib/operation-effect";

type SnapshotDecisionsProps = { dashboard: Dashboard; onChanged: () => void };
type Submission = { requestID: string; action: OperatorAction };

const decisionLabels: Record<string, string> = {
  "proposal-approval": "PR approval",
  "classification-review": "Triage",
  "enable-workflow": "Enable workflow",
  rerun: "Rerun",
  cancel: "Cancel run",
  notify: "Notification",
};

const effectControls = [
  { action: "rerun", label: "Rerun failed jobs once" },
  { action: "cancel", label: "Cancel workflow run" },
  { action: "notify", label: "Post FYI comment" },
] as const;

const controlFor = (
  controls: SnapshotControl[],
  action: OperatorControlAction,
  subjectID: string,
  binding = "",
): SnapshotControl | undefined =>
  controls.find(
    (control) =>
      control.action === action && (control.subject_id ?? "") === subjectID && (control.binding_hash ?? "") === binding,
  );

const outcomeFor = (operations: SnapshotOperation[], requestID: string | undefined): SnapshotOperation | undefined => {
  if (!requestID) return undefined;

  const matching = operations.filter((operation) => operation.request_id === requestID);
  const terminal = matching.filter((operation) => operation.status !== "pending" && operation.status !== "running");
  const effect = terminal.find((operation) => operation.kind === "apply" || operation.kind === "repair");

  return effect ?? terminal.find((operation) => operation.outcome !== "approved");
};

const isUnresolvedChild = (item: SnapshotOperation): boolean => {
  if (item.kind === "repair") return item.status === "pending" && item.phases.length === 0;

  if (item.kind !== "apply" || !item.intent) return false;

  return !item.outcome || ["outcome-unknown", "timed-out", "interrupted", "cancelled"].includes(item.outcome);
};

export const SnapshotDecisions = ({ dashboard, onChanged }: SnapshotDecisionsProps): React.JSX.Element => {
  const requestIDs = useRef(new Map<string, string>());
  const pending = useRef(new Set<string>());
  const [busy, setBusy] = useState(new Set<string>());
  const [submissions, setSubmissions] = useState<Record<string, Submission>>({});
  const [guidance, setGuidance] = useState<Record<string, string>>({});
  const [error, setError] = useState<string | null>(null);

  const [expanded, setExpanded] = useState<string | null>(() =>
    new URLSearchParams(window.location.search).get("action"),
  );

  const toggle = (id: string): void => setExpanded((current) => (current === id ? null : id));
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

  const count = actions.length + retryOperations.length;

  const resume = async (requestID: string, verb: OperatorAction, subjectID: string, binding: string): Promise<void> => {
    if (pending.current.has(subjectID) || !dashboard.csrf_token) return;

    pending.current.add(subjectID);
    setBusy(new Set(pending.current));
    setError(null);

    try {
      await submitAction(
        {
          request_id: requestID,
          action: verb,
          subject_id: subjectID,
          expected_binding: binding,
          reconcile: true,
          ...(verb === "revise" && guidance[subjectID]?.trim() ? { guidance: guidance[subjectID].trim() } : {}),
        },
        dashboard.csrf_token,
      );
      onChanged();
    } catch (caught) {
      setError(caught instanceof Error ? caught.message : "The pending request could not be checked.");
    } finally {
      pending.current.delete(subjectID);
      setBusy(new Set(pending.current));
    }
  };

  const decide = async (action: PendingSnapshotAction, verb: OperatorAction): Promise<void> => {
    const key = `${action.id}:${verb}`;

    const previous = submissions[action.id];

    if (
      pending.current.has(action.id) ||
      !dashboard.csrf_token ||
      (previous && !outcomeFor(dashboard.operations ?? [], previous.requestID))
    )
      return;

    pending.current.add(action.id);
    setBusy(new Set(pending.current));
    setError(null);

    const requestID = requestIDs.current.get(key) ?? newActionRequestID();

    requestIDs.current.set(key, requestID);

    try {
      await submitAction(
        {
          request_id: requestID,
          action: verb,
          subject_id: action.id,
          expected_binding: action.binding_hash,
          ...(verb === "revise" && guidance[action.id]?.trim() ? { guidance: guidance[action.id].trim() } : {}),
        },
        dashboard.csrf_token,
      );
      setSubmissions((current) => ({ ...current, [action.id]: { requestID, action: verb } }));
      requestIDs.current.delete(key);
      onChanged();
    } catch (caught) {
      setError(caught instanceof Error ? caught.message : "The decision could not be submitted.");
    } finally {
      pending.current.delete(action.id);
      setBusy(new Set(pending.current));
    }
  };

  const retry = async (operation: SnapshotOperation): Promise<void> => {
    const key = `${operation.id}:retry`;

    if (pending.current.has(operation.id) || submissions[operation.id] || !dashboard.csrf_token) return;

    pending.current.add(operation.id);
    setBusy(new Set(pending.current));
    setError(null);

    const requestID = requestIDs.current.get(key) ?? newActionRequestID();

    requestIDs.current.set(key, requestID);

    try {
      await submitAction(
        { request_id: requestID, action: "retry", subject_id: operation.id, expected_binding: "" },
        dashboard.csrf_token,
      );
      setSubmissions((current) => ({ ...current, [operation.id]: { requestID, action: "retry" } }));
      requestIDs.current.delete(key);
      onChanged();
    } catch (caught) {
      setError(caught instanceof Error ? caught.message : "The retry could not be submitted.");
    } finally {
      pending.current.delete(operation.id);
      setBusy(new Set(pending.current));
    }
  };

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
          {error}
        </div>
      )}
      <div className="snapshot-action-list">
        {actions.map((action) => {
          const submission = submissions[action.id];
          const requestID = submission?.requestID ?? action.request_id;
          const outcome = outcomeFor(operations, requestID);
          const child = unresolved.get(action.request_id);
          const resumeAction = child?.kind === "apply" ? child.intent?.action : "revise";
          const effectURL = outcome ? pullRequestEffectURL(outcome) : undefined;
          const approve = controlFor(controls, "approve", action.id, action.binding_hash);
          const reject = controlFor(controls, "reject", action.id, action.binding_hash);
          const revise = controlFor(controls, "revise", action.id, action.binding_hash);

          const canMutate = Boolean(
            dashboard.mutations_enabled &&
            dashboard.csrf_token &&
            action.state === "pending" &&
            (!submission || outcome) &&
            !busy.has(action.id),
          );

          const proposal = action.kind === "proposal-approval";

          const awaitingLabel =
            action.state === "approved"
              ? `Approved · ${requestID}. Awaiting the apply outcome.`
              : `Submitted · ${submission?.action ?? "decision"} · ${requestID}. Awaiting the next snapshot.`;

          return (
            <DecisionCard
              key={action.id}
              id={action.id}
              repository={action.repository}
              title={action.title}
              label={decisionLabels[action.kind] ?? action.kind.replaceAll("-", " ")}
              expanded={expanded === action.id}
              onToggle={() => toggle(action.id)}
            >
              <p>{action.summary}</p>
              <small>Created {relativeTime(action.created_at)}</small>
              {action.review && (
                <dl className="approval-evidence__details">
                  <div>
                    <dt>Upstream base</dt>
                    <dd>
                      <ExternalLink
                        url={`https://github.com/${action.repository}/commit/${action.review.base_sha}`}
                        label={action.review.base_sha.slice(0, 12)}
                      />
                    </dd>
                  </div>
                  <div>
                    <dt>Proposed commit</dt>
                    <dd>
                      <ExternalLink
                        url={`https://github.com/${action.review.staging_repository}/commit/${action.review.staging_commit_sha}`}
                        label={action.review.staging_commit_sha.slice(0, 12)}
                      />
                    </dd>
                  </div>
                </dl>
              )}
              <div className="action-card__meta">
                {action.review?.failure_url && (
                  <ExternalLink url={action.review.failure_url} label="View failed GitHub run" />
                )}
                {action.operation_id && (
                  <AppLink
                    className="app-link"
                    href={`/workflows/operations/${encodeURIComponent(action.operation_id)}`}
                  >
                    Review patch and logs
                  </AppLink>
                )}
              </div>
              {proposal && (
                <label className="guidance-field">
                  <span>Revision guidance</span>
                  <textarea
                    value={guidance[action.id] ?? ""}
                    onChange={(event) => setGuidance((current) => ({ ...current, [action.id]: event.target.value }))}
                    maxLength={4000}
                    placeholder="Explain what the next agent attempt should change…"
                  />
                </label>
              )}
              <div className="action-card__controls">
                {child && action.request_id && resumeAction && resumeAction !== "enable-workflow" && (
                  <Button
                    importance="secondary"
                    disabled={
                      !dashboard.mutations_enabled ||
                      !dashboard.csrf_token ||
                      busy.has(action.id) ||
                      (resumeAction === "revise" && !guidance[action.id]?.trim())
                    }
                    onClick={() => void resume(action.request_id ?? "", resumeAction, action.id, action.binding_hash)}
                  >
                    {child.kind === "apply" ? "Check GitHub for the effect" : "Resume repair dispatch"}
                  </Button>
                )}
                {!proposal &&
                  effectControls.map(({ action: verb, label }) => {
                    const control = controlFor(controls, verb, action.id, action.binding_hash);

                    return control ? (
                      <Button
                        key={verb}
                        importance="secondary"
                        disabled={!canMutate || !control.enabled}
                        onClick={() => void decide(action, verb)}
                      >
                        {label}
                      </Button>
                    ) : null;
                  })}
                {proposal && (
                  <Button
                    importance="primary"
                    anticipation="constructive"
                    disabled={!canMutate || !approve?.enabled || !action.review}
                    onClick={() => void decide(action, "approve")}
                  >
                    Approve and open PR
                  </Button>
                )}
                {proposal && (
                  <Button
                    importance="secondary"
                    disabled={!canMutate || !revise?.enabled || !(guidance[action.id] ?? "").trim()}
                    onClick={() => void decide(action, "revise")}
                  >
                    Request agent revision
                  </Button>
                )}
                {proposal && (
                  <Button
                    importance="tertiary"
                    anticipation="destructive"
                    disabled={!canMutate || !reject?.enabled}
                    onClick={() => void decide(action, "reject")}
                  >
                    Decline proposal
                  </Button>
                )}
              </div>
              {requestID && (
                <p className="control-help" role="status">
                  {outcome
                    ? `${outcome.label} · ${outcome.reason ?? outcome.outcome ?? "Outcome recorded"} · ${requestID}`
                    : awaitingLabel}
                </p>
              )}
              {effectURL && <ExternalLink url={effectURL} label="Open the resulting pull request" />}
            </DecisionCard>
          );
        })}
        {retryOperations.map((operation) => {
          const submission = submissions[operation.id];
          const outcome = outcomeFor(dashboard.operations ?? [], submission?.requestID);
          const control = controlFor(controls, "retry", operation.id);
          const pendingRequest = pendingRetries.get(operation.id);

          return (
            <DecisionCard
              key={operation.id}
              id={operation.id}
              repository={operation.subject?.repository}
              title={operation.label}
              label="Repair retry"
              expanded={expanded === operation.id}
              onToggle={() => toggle(operation.id)}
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
                onClick={() => void retry(operation)}
              >
                Retry repair with a fresh budget
              </Button>
              {pendingRequest && (
                <Button
                  importance="secondary"
                  disabled={!dashboard.mutations_enabled || !dashboard.csrf_token || busy.has(operation.id)}
                  onClick={() => void resume(pendingRequest, "retry", operation.id, "")}
                >
                  Resume repair dispatch
                </Button>
              )}
              {submission && (
                <p className="control-help" role="status">
                  {outcome ? `${outcome.label} · ${outcome.request_id}` : `Submitted · retry · ${submission.requestID}`}
                </p>
              )}
              <AppLink className="app-link" href={`/workflows/operations/${encodeURIComponent(operation.id)}`}>
                Inspect the failed repair
              </AppLink>
            </DecisionCard>
          );
        })}
        {count === 0 && <EmptyState>No decisions pending.</EmptyState>}
      </div>
    </section>
  );
};
