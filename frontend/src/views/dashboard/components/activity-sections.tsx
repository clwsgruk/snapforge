import { ExternalLink } from "@monitor/views/dashboard/components/external-link";
import type { Dashboard } from "@monitor/views/dashboard/dashboard.types";
import { Card } from "@monitor/views/dashboard/lib/canonical";
import { roleLabel } from "@monitor/views/dashboard/lib/format";

export const ActivitySections = ({ dashboard }: { dashboard: Dashboard }): React.JSX.Element => {
  const configurationCount = dashboard.disabled_workflows.length + dashboard.workflow_filename_drift.length;

  return (
    <>
      <section className="detail-grid" id="activity" aria-label="Repository activity">
        <Card title={`Testing issues · ${dashboard.testing_issues.length}`}>
          <ul className="p-list--divided compact-list">
            {dashboard.testing_issues.slice(0, 6).map((issue) => (
              <li className="p-list__item" key={`${issue.repo}:${issue.number}`}>
                <ExternalLink url={issue.url} label={`${issue.repo.replace("snapcrafters/", "")} #${issue.number}`} />
                <span>{issue.title}</span>
              </li>
            ))}
            {dashboard.testing_issues.length === 0 && <li className="muted">No open testing issues.</li>}
          </ul>
        </Card>
        <Card title={`Open pull requests · ${dashboard.pull_requests.length}`}>
          <ul className="p-list--divided compact-list">
            {dashboard.pull_requests.slice(0, 6).map((pullRequest) => (
              <li className="p-list__item" key={`${pullRequest.repo}:${pullRequest.number}`}>
                <ExternalLink
                  url={pullRequest.url}
                  label={`${pullRequest.repo.replace("snapcrafters/", "")} #${pullRequest.number}`}
                />
                <span>{pullRequest.title}</span>
              </li>
            ))}
            {dashboard.pull_requests.length === 0 && <li className="muted">No open pull requests.</li>}
          </ul>
        </Card>
      </section>

      <section className="detail-grid" aria-label="Monitor diagnostics">
        <Card title={`Workflow configuration · ${configurationCount}`}>
          <ul className="p-list--divided compact-list">
            {dashboard.disabled_workflows.slice(0, 4).map((workflow) => (
              <li className="p-list__item" key={`${workflow.repo}:${workflow.path}:disabled`}>
                <ExternalLink url={workflow.html_url} label={workflow.repo.replace("snapcrafters/", "")} />
                <span>Disabled {roleLabel(workflow.role ?? "workflow")}</span>
              </li>
            ))}
            {dashboard.workflow_filename_drift.slice(0, 4).map((workflow) => (
              <li className="p-list__item" key={`${workflow.repo}:${workflow.path}:drift`}>
                <strong>{workflow.repo.replace("snapcrafters/", "")}</strong>
                <span>
                  {workflow.path} → {workflow.expected_path}
                </span>
              </li>
            ))}
            {configurationCount === 0 && <li className="muted">No disabled workflows or filename drift.</li>}
          </ul>
        </Card>
        <Card title={`Configuration errors · ${dashboard.config_errors.length}`}>
          <ul className="p-list--divided compact-list">
            {dashboard.config_errors.slice(0, 6).map((item, index) => (
              <li className="p-list__item" key={`${item.scope ?? "config"}:${index}`}>
                <strong>{item.scope ?? "Configuration"}</strong>
                <span>
                  <ExternalLink url={item.url} label={item.message} />
                </span>
              </li>
            ))}
            {dashboard.config_errors.length === 0 && <li className="muted">Inventory configuration is valid.</li>}
          </ul>
        </Card>
      </section>
    </>
  );
};
