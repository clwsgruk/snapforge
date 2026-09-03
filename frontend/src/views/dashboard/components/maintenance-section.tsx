import { Button, Chip } from "@canonical/react-ds-global";
import { useState } from "react";

import type { ActionItem, Dashboard, Execution } from "@monitor/views/dashboard/dashboard.types";
import { cancelExecution, decideAction, type DecisionInput } from "@monitor/views/dashboard/lib/dashboard-action";
import { relativeTime } from "@monitor/views/dashboard/lib/format";

type MaintenanceSectionProps = {
  dashboard: Dashboard;
  onChanged: () => void;
};

const isActive = (item: Execution): boolean => ["queued", "running", "retrying"].includes(item.status);

export const MaintenanceSection = ({ dashboard, onChanged }: MaintenanceSectionProps): React.JSX.Element => {
  const actions = (dashboard.action_items ?? []).filter((item) => item.state === "pending");
  const executions = dashboard.executions ?? [];
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [guidance, setGuidance] = useState<Record<string, string>>({});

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

  const cancel = async (item: Execution): Promise<void> => {
    if (!dashboard.csrf_token) return;
    setBusy(item.id);
    setError(null);
    try {
      await cancelExecution(item.id, dashboard.csrf_token);
      onChanged();
    } catch (caught) {
      setError(caught instanceof Error ? caught.message : "The execution could not be cancelled.");
    } finally {
      setBusy(null);
    }
  };

  return (
    <section className="workspace-panel" id="maintenance" aria-labelledby="maintenance-heading">
      <div className="workspace-panel__header">
        <div>
          <h2 id="maintenance-heading">Maintenance queue</h2>
          <p>Decisions are durable. Repository changes are never submitted as pull requests before approval.</p>
        </div>
      </div>
      {error && (
        <div className="notification negative" role="alert">
          {error}
        </div>
      )}
      <div className="maintenance-grid">
        <article>
          <h3>Needs your decision · {actions.length}</h3>
          <ul className="compact-list decision-list">
            {actions.map((item) => (
              <li key={item.id}>
                <strong>{item.title}</strong>
                <span>
                  {item.repository.replace("snapcrafters/", "")} · {item.summary}
                </span>
                <div className="decision-list__controls">
                  {item.kind === "classification-review" ? (
                    <>
                      <Button
                        disabled={busy === item.id}
                        onClick={() => void decide(item, { state: "approved", disposition: "transient" })}
                      >
                        Transient
                      </Button>
                      <Button
                        disabled={busy === item.id}
                        onClick={() => void decide(item, { state: "approved", disposition: "non-transient" })}
                      >
                        Needs remediation
                      </Button>
                    </>
                  ) : (
                    <>
                      <label className="decision-list__guidance">
                        Revision guidance
                        <textarea
                          value={guidance[item.id] ?? ""}
                          onChange={(event) =>
                            setGuidance((current) => ({ ...current, [item.id]: event.target.value }))
                          }
                          maxLength={4000}
                        />
                      </label>
                      <Button disabled={busy === item.id} onClick={() => void decide(item, { state: "approved" })}>
                        Approve PR
                      </Button>
                      <Button
                        importance="secondary"
                        disabled={busy === item.id || !(guidance[item.id] ?? "").trim()}
                        onClick={() =>
                          void decide(item, { state: "revision-requested", guidance: guidance[item.id]?.trim() })
                        }
                      >
                        Request revision
                      </Button>
                    </>
                  )}
                  <Button
                    importance="secondary"
                    disabled={busy === item.id}
                    onClick={() => void decide(item, { state: "rejected" })}
                  >
                    Reject
                  </Button>
                </div>
              </li>
            ))}
            {actions.length === 0 && <li className="muted">No decisions are waiting.</li>}
          </ul>
        </article>
        <article>
          <h3>Durable executions · {executions.length}</h3>
          <ul className="compact-list execution-list">
            {executions.slice(0, 20).map((item) => (
              <li key={item.id}>
                <div>
                  <strong>{item.kind}</strong>{" "}
                  <Chip criticality={item.status === "failed" ? "error" : "information"} value={item.status} />
                </div>
                <span>
                  {item.repository || "global discovery"} · {relativeTime(item.updated_at)} · attempt {item.attempts}
                </span>
                {item.error && <span className="execution-list__error">{item.error}</span>}
                {isActive(item) && (
                  <Button importance="secondary" disabled={busy === item.id} onClick={() => void cancel(item)}>
                    Cancel
                  </Button>
                )}
              </li>
            ))}
            {executions.length === 0 && <li className="muted">No maintenance executions have started.</li>}
          </ul>
        </article>
      </div>
    </section>
  );
};
