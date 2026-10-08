import { Button } from "@canonical/react-ds-global";
import { useRef, useState } from "react";

import { useLocation } from "@monitor/app/router";
import { EmptyState } from "@monitor/components/empty-state";
import { StatusIndicator } from "@monitor/components/status-indicator";
import type { ActionItem, Dashboard } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { repositoryName } from "@monitor/lib/repository";
import { ApprovalEvidence } from "@monitor/views/dashboard/components/approval-evidence";
import { ApprovalPrompt } from "@monitor/views/dashboard/components/approval-prompt";
import { ExternalLink } from "@monitor/views/dashboard/components/external-link";
import { decideAction, type DecisionInput } from "@monitor/views/dashboard/lib/decide-action";

type ActionQueueProps = { dashboard: Dashboard; onChanged: () => void };

export const ActionQueue = ({ dashboard, onChanged }: ActionQueueProps): React.JSX.Element => {
  const location = useLocation();
  const actions = (dashboard.action_items ?? []).filter((item) => item.state === "pending");
  const writesEnabled = dashboard.configuration["write-actions"] === true;
  const pending = useRef(new Set<string>());
  const [busy, setBusy] = useState(new Set<string>());
  const [error, setError] = useState<string | null>(null);
  const [guidance, setGuidance] = useState<Record<string, string>>({});
  const [expanded, setExpanded] = useState<string | null>(() => new URLSearchParams(location.search).get("action"));

  const decide = async (item: ActionItem, decision: DecisionInput): Promise<void> => {
    if (pending.current.has(item.id)) return;

    if (!dashboard.csrf_token) {
      setError("Dashboard controls are unavailable because no request token was issued.");

      return;
    }

    pending.current.add(item.id);
    setBusy(new Set(pending.current));
    setError(null);

    try {
      await decideAction(item, dashboard.csrf_token, decision);
      onChanged();
    } catch (caught) {
      setError(caught instanceof Error ? caught.message : "The decision could not be recorded.");
    } finally {
      pending.current.delete(item.id);
      setBusy(new Set(pending.current));
    }
  };

  return (
    <section className="action-queue" aria-labelledby="action-queue-heading">
      <div className="section-heading">
        <div>
          <span className="eyebrow">Operator queue</span>
          <h2 id="action-queue-heading">Needs your decision</h2>
        </div>
        <StatusIndicator tone={actions.length > 0 ? "warning" : "success"} label={`${actions.length} pending`} />
      </div>
      {error && (
        <div className="notification negative" role="alert">
          {error}
        </div>
      )}
      <div className="action-stack">
        {actions.map((item) => {
          const classification = item.kind === "classification-review";
          const blocked = item.kind === "blocked-failure";
          const approval = item.kind === "remediation-approval";
          const review = dashboard.approval_reviews?.[item.id];
          const sourceURL = dashboard.action_source_urls?.[item.id];
          let actionLabel = "PR approval";

          if (classification) actionLabel = "Triage";

          if (blocked) actionLabel = "Blocked";

          const isExpanded = expanded === item.id;
          const detailsID = `action-details-${encodeURIComponent(item.id)}`;

          return (
            <article className="action-card" id={`action-${encodeURIComponent(item.id)}`} key={item.id}>
              <button
                aria-controls={detailsID}
                aria-expanded={isExpanded}
                className="action-card__header"
                onClick={() => setExpanded(isExpanded ? null : item.id)}
                type="button"
              >
                <div>
                  <span className="eyebrow">{repositoryName(item.repository)}</span>
                  <h3>{item.title.replace(/^Classify\s+/, "")}</h3>
                </div>
                <span className="action-card__header-end">
                  <StatusIndicator tone={classification || blocked ? "warning" : "information"} label={actionLabel} />
                  <span aria-hidden="true" className="action-card__indicator">
                    {isExpanded ? "Hide" : "Show"}
                  </span>
                </span>
              </button>
              {isExpanded && (
                <div className="action-card__body" id={detailsID}>
                  {approval && review ? (
                    <ApprovalPrompt summary={review.summary} />
                  ) : (
                    <p className="action-card__summary">
                      {item.summary.replace(/artifact:\/\/\S+/g, "(see patch and logs)")}
                    </p>
                  )}
                  <div className="action-card__meta">
                    <span>Queued {relativeTime(item.created_at)}</span>
                    {!approval && sourceURL && <ExternalLink url={sourceURL} label="Inspect the failed run" />}
                  </div>
                  {approval && (
                    <ApprovalEvidence review={review} executionID={item.execution_id} failureURL={sourceURL} />
                  )}
                  {blocked && (
                    <>
                      <div className="action-card__controls">
                        <Button
                          importance="primary"
                          disabled={busy.has(item.id)}
                          onClick={() => void decide(item, { state: "acknowledged" })}
                        >
                          Acknowledge
                        </Button>
                      </div>
                      <p className="control-help">
                        No rerun or remediation will be attempted. The finding remains visible until a later observation
                        resolves it.
                      </p>
                    </>
                  )}
                  {!blocked && classification && (
                    <>
                      <label className="guidance-field">
                        <span>
                          Guidance for the remediation agent <small>optional</small>
                        </span>
                        <textarea
                          value={guidance[item.id] ?? ""}
                          onChange={(event) =>
                            setGuidance((current) => ({ ...current, [item.id]: event.target.value }))
                          }
                          maxLength={4000}
                          placeholder="Useful constraints, likely causes, files to preserve, or validation expectations…"
                        />
                      </label>
                      <div className="action-card__controls">
                        <Button
                          importance="primary"
                          anticipation="constructive"
                          disabled={busy.has(item.id) || !writesEnabled}
                          onClick={() =>
                            void decide(item, {
                              state: "approved",
                              disposition: "non-transient",
                              guidance: guidance[item.id]?.trim(),
                            })
                          }
                        >
                          Start remediation
                        </Button>
                        <Button
                          importance="secondary"
                          disabled={busy.has(item.id) || !writesEnabled}
                          onClick={() => void decide(item, { state: "approved", disposition: "transient" })}
                        >
                          Rerun failed jobs once
                        </Button>
                        <Button
                          importance="tertiary"
                          anticipation="destructive"
                          disabled={busy.has(item.id)}
                          onClick={() => void decide(item, { state: "rejected" })}
                        >
                          Dismiss this review
                        </Button>
                      </div>
                      <p className="control-help">
                        {writesEnabled
                          ? "Dismiss closes this review without a rerun or remediation. The finding remains visible until a later observation resolves it."
                          : "Remediation and reruns are unavailable because GitHub write actions are disabled for this deployment."}
                      </p>
                    </>
                  )}
                  {!blocked && !classification && (
                    <>
                      <label className="guidance-field">
                        <span>Revision guidance</span>
                        <textarea
                          value={guidance[item.id] ?? ""}
                          onChange={(event) =>
                            setGuidance((current) => ({ ...current, [item.id]: event.target.value }))
                          }
                          maxLength={4000}
                          placeholder="Explain what the next agent attempt should change…"
                        />
                      </label>
                      <div className="action-card__controls">
                        <Button
                          importance="primary"
                          anticipation="constructive"
                          disabled={busy.has(item.id) || !writesEnabled || !review?.compare_url}
                          onClick={() => void decide(item, { state: "approved" })}
                        >
                          Approve and open PR
                        </Button>
                        <Button
                          importance="secondary"
                          disabled={busy.has(item.id) || !(guidance[item.id] ?? "").trim()}
                          onClick={() =>
                            void decide(item, { state: "revision-requested", guidance: guidance[item.id]?.trim() })
                          }
                        >
                          Request agent revision
                        </Button>
                        <Button
                          importance="tertiary"
                          anticipation="destructive"
                          disabled={busy.has(item.id)}
                          onClick={() => void decide(item, { state: "rejected" })}
                        >
                          Decline proposal
                        </Button>
                      </div>
                    </>
                  )}
                </div>
              )}
            </article>
          );
        })}
        {actions.length === 0 && <EmptyState>No decisions pending.</EmptyState>}
      </div>
    </section>
  );
};
