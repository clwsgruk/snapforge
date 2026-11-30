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
import { repositoryName } from "@monitor/lib/repository";
import { ExternalLink } from "@monitor/views/dashboard/components/external-link";
import { pullRequestEffectURL } from "@monitor/views/dashboard/lib/operation-effect";
import { newActionRequestID, submitAction, type OperatorAction } from "@monitor/views/dashboard/lib/submit-action";

type SnapshotDecisionsProps = { dashboard: Dashboard; onChanged: () => void };
type Submission = { requestID: string; action: OperatorAction };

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

  return operations.find((operation) => operation.request_id === requestID && operation.status !== "pending");
};

export const SnapshotDecisions = ({ dashboard, onChanged }: SnapshotDecisionsProps): React.JSX.Element => {
  const actions = (dashboard.pending_actions ?? []).filter(
    (action) => action.state === "pending" || action.state === "submitted",
  );

  const retryOperations = (dashboard.operations ?? []).filter((operation) =>
    controlFor(dashboard.allowed_controls ?? [], "retry", operation.id),
  );

  const requestIDs = useRef(new Map<string, string>());
  const pending = useRef(new Set<string>());
  const [busy, setBusy] = useState(new Set<string>());
  const [submissions, setSubmissions] = useState<Record<string, Submission>>({});
  const [guidance, setGuidance] = useState<Record<string, string>>({});
  const [error, setError] = useState<string | null>(null);
  const controls = dashboard.allowed_controls ?? [];

  const decide = async (action: PendingSnapshotAction, verb: OperatorAction): Promise<void> => {
    const key = `${action.id}:${verb}`;

    if (pending.current.has(key) || !dashboard.csrf_token) return;

    pending.current.add(key);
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
      pending.current.delete(key);
      setBusy(new Set(pending.current));
    }
  };

  const retry = async (operation: SnapshotOperation): Promise<void> => {
    const key = `${operation.id}:retry`;

    if (pending.current.has(key) || !dashboard.csrf_token) return;

    pending.current.add(key);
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
      pending.current.delete(key);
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
        <StatusIndicator tone={actions.length > 0 ? "warning" : "success"} label={`${actions.length} pending`} />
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
          const outcome = outcomeFor(dashboard.operations ?? [], requestID);
          const effectURL = outcome ? pullRequestEffectURL(outcome) : undefined;
          const approve = controlFor(controls, "approve", action.id, action.binding_hash);
          const reject = controlFor(controls, "reject", action.id, action.binding_hash);
          const revise = controlFor(controls, "revise", action.id, action.binding_hash);
          const canMutate = Boolean(dashboard.mutations_enabled && dashboard.csrf_token && !outcome);
          const proposal = action.kind === "proposal-approval";

          return (
            <article key={action.id} id={`action-${encodeURIComponent(action.id)}`}>
              <span className="eyebrow">{repositoryName(action.repository)}</span>
              <h3>{action.title}</h3>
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
                {!proposal &&
                  effectControls.map(({ action: verb, label }) => {
                    const control = controlFor(controls, verb, action.id, action.binding_hash);

                    return (
                      <Button
                        key={verb}
                        importance="secondary"
                        disabled={!canMutate || !control?.enabled || busy.has(`${action.id}:${verb}`)}
                        onClick={() => void decide(action, verb)}
                      >
                        {label}
                      </Button>
                    );
                  })}
                {proposal && (
                  <Button
                    importance="primary"
                    anticipation="constructive"
                    disabled={!canMutate || !approve?.enabled || !action.review || busy.has(`${action.id}:approve`)}
                    onClick={() => void decide(action, "approve")}
                  >
                    Approve and open PR
                  </Button>
                )}
                {proposal && (
                  <Button
                    importance="secondary"
                    disabled={
                      !canMutate ||
                      !revise?.enabled ||
                      !(guidance[action.id] ?? "").trim() ||
                      busy.has(`${action.id}:revise`)
                    }
                    onClick={() => void decide(action, "revise")}
                  >
                    Request agent revision
                  </Button>
                )}
                <Button
                  importance="tertiary"
                  anticipation="destructive"
                  disabled={!canMutate || !reject?.enabled || busy.has(`${action.id}:reject`)}
                  onClick={() => void decide(action, "reject")}
                >
                  Decline proposal
                </Button>
              </div>
              {requestID && (
                <p className="control-help" role="status">
                  {outcome
                    ? `${outcome.label} · ${outcome.reason ?? outcome.outcome ?? "Outcome recorded"} · ${requestID}`
                    : `Submitted · ${submission?.action ?? "decision"} · ${requestID}. Awaiting the next snapshot.`}
                </p>
              )}
              {effectURL && <ExternalLink url={effectURL} label="Open the resulting pull request" />}
            </article>
          );
        })}
        {retryOperations.map((operation) => {
          const submission = submissions[operation.id];
          const outcome = outcomeFor(dashboard.operations ?? [], submission?.requestID);
          const control = controlFor(controls, "retry", operation.id);

          return (
            <article key={operation.id}>
              <span className="eyebrow">{operation.subject?.repository ?? "Repair retry"}</span>
              <h3>{operation.label}</h3>
              <p>{operation.reason ?? "The recorded repair is eligible for an operator retry."}</p>
              <Button
                importance="secondary"
                disabled={
                  !dashboard.mutations_enabled ||
                  !dashboard.csrf_token ||
                  !control?.enabled ||
                  Boolean(outcome) ||
                  busy.has(`${operation.id}:retry`)
                }
                onClick={() => void retry(operation)}
              >
                Retry repair with a fresh budget
              </Button>
              {submission && (
                <p className="control-help" role="status">
                  {outcome ? `${outcome.label} · ${outcome.request_id}` : `Submitted · retry · ${submission.requestID}`}
                </p>
              )}
              <AppLink className="app-link" href={`/workflows/operations/${encodeURIComponent(operation.id)}`}>
                Inspect the failed repair
              </AppLink>
            </article>
          );
        })}
        {actions.length === 0 && retryOperations.length === 0 && <EmptyState>No decisions pending.</EmptyState>}
      </div>
    </section>
  );
};
