import { Button, Chip } from "@canonical/react-ds-global";
import { useState } from "react";

import { useLocation } from "@monitor/app/router";
import type { ActionItem, Dashboard } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { repositoryName } from "@monitor/lib/repository";
import { ApprovalEvidence } from "@monitor/views/dashboard/components/approval-evidence";
import { ExternalLink } from "@monitor/views/dashboard/components/external-link";
import { decideAction, type DecisionInput } from "@monitor/views/dashboard/lib/decide-action";

type ActionQueueProps = { dashboard: Dashboard; onChanged: () => void };

export const ActionQueue = ({ dashboard, onChanged }: ActionQueueProps): React.JSX.Element => {
  const location = useLocation();
  const actions = (dashboard.action_items ?? []).filter((item) => item.state === "pending");
  const findings = new Map((dashboard.findings ?? []).map((item) => [item.id, item]));
  const writesEnabled = dashboard.configuration["write-actions"] === true;
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [guidance, setGuidance] = useState<Record<string, string>>({});
  const [expanded, setExpanded] = useState<string | null>(() => new URLSearchParams(location.search).get("action"));

  const decide = async (item: ActionItem, decision: DecisionInput): Promise<void> => {
    if (!dashboard.csrf_token) {
      setError("Dashboard controls are unavailable because no request token was issued.");
      return;
    }
    setBusy(item.id);
    setError(null);
    try {
      await decideAction(item, dashboard.csrf_token, decision);
      onChanged();
    } catch (caught) {
      setError(caught instanceof Error ? caught.message : "The decision could not be recorded.");
    } finally {
      setBusy(null);
    }
  };

  return (
    <section className="action-queue" aria-labelledby="action-queue-heading">
      <div className="section-heading">
        <div>
          <span className="eyebrow">Operator queue</span>
          <h2 id="action-queue-heading">Needs your decision</h2>
        </div>
        <Chip criticality={actions.length > 0 ? "warning" : "success"} value={`${actions.length} pending`} />
      </div>
      {error && (
        <div className="notification negative" role="alert">
          {error}
        </div>
      )}
      <div className="action-stack">
        {actions.map((item) => {
          const finding = item.finding_id ? findings.get(item.finding_id) : undefined;
          const classification = item.kind === "classification-review";
          const blocked = item.kind === "blocked-failure";
          const approval = item.kind === "remediation-approval";
          const review = dashboard.approval_reviews?.[item.id];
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
                  <Chip criticality={classification || blocked ? "warning" : "information"} value={actionLabel} />
                  <span aria-hidden="true" className="action-card__indicator">
                    {isExpanded ? "Hide" : "Show"}
                  </span>
                </span>
              </button>
              {isExpanded && (
                <div className="action-card__body" id={detailsID}>
                  <p className="action-card__summary">
                    {(review?.summary ?? item.summary).replace(/artifact:\/\/\S+/g, "(see patch and logs)")}
                  </p>
                  <div className="action-card__meta">
                    <span>Queued {relativeTime(item.created_at)}</span>
                    {!approval && finding?.source_url && (
                      <ExternalLink url={finding.source_url} label="Inspect the failed run" />
                    )}
                  </div>
                  {approval && (
                    <ApprovalEvidence
                      review={review}
                      executionID={item.execution_id}
                      failureURL={finding?.source_url}
                    />
                  )}
                  {blocked && (
                    <>
                      <div className="action-card__controls">
                        <Button
                          importance="primary"
                          disabled={busy === item.id}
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
                          disabled={busy === item.id || !writesEnabled}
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
                          disabled={busy === item.id || !writesEnabled}
                          onClick={() => void decide(item, { state: "approved", disposition: "transient" })}
                        >
                          Rerun failed jobs once
                        </Button>
                        <Button
                          importance="tertiary"
                          anticipation="destructive"
                          disabled={busy === item.id}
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
                          disabled={busy === item.id || !writesEnabled || !review?.compare_url}
                          onClick={() => void decide(item, { state: "approved" })}
                        >
                          Approve and open PR
                        </Button>
                        <Button
                          importance="secondary"
                          disabled={busy === item.id || !(guidance[item.id] ?? "").trim()}
                          onClick={() =>
                            void decide(item, { state: "revision-requested", guidance: guidance[item.id]?.trim() })
                          }
                        >
                          Request agent revision
                        </Button>
                        <Button
                          importance="tertiary"
                          anticipation="destructive"
                          disabled={busy === item.id}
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
        {actions.length === 0 && (
          <div className="empty-state action-queue__empty">
            <h3>You’re all caught up</h3>
            <p>No durable decisions are waiting.</p>
          </div>
        )}
      </div>
    </section>
  );
};
