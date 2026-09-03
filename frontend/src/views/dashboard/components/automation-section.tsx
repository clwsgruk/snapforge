import { ExternalLink } from "@monitor/views/dashboard/components/external-link";
import type { AuditEntry } from "@monitor/views/dashboard/dashboard.types";
import { relativeTime } from "@monitor/views/dashboard/lib/format";

type AutomationSectionProps = {
  actions: AuditEntry[];
  configuration: Record<string, string | number | boolean | null>;
};

export const AutomationSection = ({ actions, configuration }: AutomationSectionProps): React.JSX.Element => (
  <section className="workspace-panel" id="automation" aria-labelledby="actions-heading">
    <div className="workspace-panel__header">
      <div>
        <h2 id="actions-heading">Automation audit</h2>
        <p>Durable history of actions planned or executed by the monitor.</p>
      </div>
    </div>
    <div className="workspace-panel__body">
      <p className="muted">
        Harness <strong>{String(configuration.agent ?? "unknown")}</strong> · Model{" "}
        <strong>{String(configuration.model ?? "unknown")}</strong> · Guardrails{" "}
        <strong>{configuration["guardrails-enabled"] === true ? "enabled" : "invalid"}</strong> · Writes{" "}
        <strong>{configuration["write-actions"] === true ? "enabled" : "disabled"}</strong>
      </p>
      <ul className="compact-list action-list">
        {actions.slice(0, 10).map((item, index) => (
          <li key={item.id || `${item.repo}:${item.action}:${index}`}>
            <ExternalLink url={item.url} label={item.repo.replace("snapcrafters/", "") || "unknown"} />
            <span>
              {item.action} · {item.status}
              {item.recorded_at ? ` · ${relativeTime(item.recorded_at)}` : ""}
              {item.issue_number ? ` · issue #${item.issue_number}` : ""}
              {item.pr_number ? ` · PR #${item.pr_number}` : ""}
              {item.error_code ? ` · ${item.error_code}` : ""}
            </span>
            {item.reason && <span className="action-list__reason">{item.reason}</span>}
          </li>
        ))}
        {actions.length === 0 && <li className="muted">No actions have been planned or executed.</li>}
      </ul>
    </div>
  </section>
);
