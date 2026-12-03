import { EmptyTableRow } from "@monitor/components/empty-state";
import { TableSurface } from "@monitor/components/table-surface";
import type { Dashboard } from "@monitor/lib/dashboard-types";
import { repositoryName } from "@monitor/lib/repository";
import { EnableWorkflowButton } from "@monitor/views/dashboard/components/enable-workflow-button";
import { ExternalLink } from "@monitor/views/dashboard/components/external-link";
import type { DecisionRequests } from "@monitor/views/dashboard/hooks/use-decision-requests";
import { enablementStatus, workflowEnableAction } from "@monitor/views/dashboard/lib/workflow-enablement";

const stateLabel = (state: string): string => {
  if (state === "disabled_inactivity") return "Disabled due to inactivity";

  if (state === "disabled_manually") return "Disabled manually";

  return state.charAt(0).toUpperCase() + state.slice(1).replaceAll("_", " ");
};

export const DisabledWorkflows = ({
  dashboard,
  requests,
}: {
  dashboard: Dashboard;
  requests: DecisionRequests;
}): React.JSX.Element => (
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
          {dashboard.disabled_workflows.map((workflow) => {
            const action = workflowEnableAction(dashboard, workflow);
            const submittedID = action && requests.submissions[action.id]?.requestID;

            return (
              <tr key={`${workflow.repo}:${workflow.path}`}>
                <td>
                  <strong>{repositoryName(workflow.repo)}</strong>
                </td>
                <td>
                  <ExternalLink url={workflow.html_url} label={workflow.name || workflow.path} />
                </td>
                <td>{stateLabel(workflow.state)}</td>
                <td>
                  <div className="workflow-enablement">
                    <span>
                      <span className="workflow-enablement__mobile-label" aria-hidden="true">
                        Re-enabled?{" "}
                      </span>
                      {enablementStatus(dashboard, action, submittedID)}
                    </span>
                    {action?.state === "pending" && (
                      <EnableWorkflowButton action={action} dashboard={dashboard} requests={requests} />
                    )}
                    {action && requests.error?.subjectID === action.id && (
                      <span role="alert">{requests.error.message}</span>
                    )}
                  </div>
                </td>
              </tr>
            );
          })}
          {dashboard.disabled_workflows.length === 0 && (
            <EmptyTableRow columns={4}>No disabled workflows.</EmptyTableRow>
          )}
        </tbody>
      </table>
    </TableSurface>
  </section>
);
