import type { Action } from "@monitor/views/dashboard/dashboard.types";
import { relativeTime } from "@monitor/views/dashboard/lib/format";

export const AutomationSection = ({ actions }: { actions: Action[] }): React.JSX.Element => (
  <section className="workspace-panel" id="automation" aria-labelledby="actions-heading">
    <div className="workspace-panel__header">
      <div>
        <h2 id="actions-heading">Latest cycle actions</h2>
        <p>Read-only audit of automation planned or executed by the monitor.</p>
      </div>
    </div>
    <div className="workspace-panel__body">
      <ul className="p-list--divided compact-list action-list">
        {actions.slice(0, 10).map((item, index) => (
          <li className="p-list__item" key={`${item.repo}:${item.action}:${index}`}>
            <strong>{item.repo.replace("snapcrafters/", "")}</strong>
            <span>
              {item.action} · {item.status}
              {item.recorded_at ? ` · ${relativeTime(item.recorded_at)}` : ""}
            </span>
          </li>
        ))}
        {actions.length === 0 && <li className="muted">No actions were planned or executed in this cycle.</li>}
      </ul>
    </div>
  </section>
);
