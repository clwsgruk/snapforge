import { EmptyTableRow } from "@monitor/components/empty-state";
import { TableSurface } from "@monitor/components/table-surface";
import type { Dashboard } from "@monitor/lib/dashboard-types";
import { repositoryName } from "@monitor/lib/repository";
import { ExternalLink } from "@monitor/views/dashboard/components/external-link";
import type { DecisionRequests } from "@monitor/views/dashboard/hooks/use-decision-requests";
import { disabledWorkflowStatus, workflowEnableAction } from "@monitor/views/dashboard/lib/workflow-enablement";

const stateLabel = (state: string): string => {
  if (state === "disabled_inactivity") return "Disabled due to inactivity";

  if (state === "disabled_manually") return "Disabled manually";

  return state.charAt(0).toUpperCase() + state.slice(1).replaceAll("_", " ");
};

export const DisabledWorkflows = ({
  dashboard,
  submissions,
}: {
  dashboard: Dashboard;
  submissions: DecisionRequests["submissions"];
}): React.JSX.Element => {
  const rows = dashboard.disabled_workflows.flatMap((workflow) => {
    const action = workflowEnableAction(dashboard, workflow);
    const status = disabledWorkflowStatus(dashboard, action, action && submissions[action.id]?.requestID);

    return status === undefined ? [] : [{ workflow, status }];
  });

  return (
    <section className="attention-panel" aria-labelledby="disabled-workflows-heading">
      <div className="section-heading">
        <h2 id="disabled-workflows-heading">Disabled workflows</h2>
      </div>
      <TableSurface className="github-workflow-table-shell">
        <table
          className="monitor-table monitor-table--stacked disabled-workflows"
          aria-labelledby="disabled-workflows-heading"
        >
          <thead>
            <tr>
              <th>Repository</th>
              <th>Workflow</th>
              <th>Observed status</th>
              <th>Re-enabled?</th>
            </tr>
          </thead>
          <tbody>
            {rows.map(({ workflow, status }) => (
              <tr key={`${workflow.repo}:${workflow.path}`}>
                <td>
                  <strong>{repositoryName(workflow.repo)}</strong>
                </td>
                <td>
                  <ExternalLink url={workflow.html_url} label={workflow.name || workflow.path} />
                </td>
                <td>{stateLabel(workflow.state)}</td>
                <td>
                  <span className="workflow-enablement__mobile-label" aria-hidden="true">
                    Re-enabled?{" "}
                  </span>
                  {status}
                </td>
              </tr>
            ))}
            {rows.length === 0 && <EmptyTableRow columns={4}>No disabled workflows.</EmptyTableRow>}
          </tbody>
        </table>
      </TableSurface>
    </section>
  );
};
