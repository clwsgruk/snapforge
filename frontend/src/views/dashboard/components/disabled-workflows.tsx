import type { Dashboard, Workflow } from "@monitor/lib/dashboard-types";
import { repositoryName } from "@monitor/lib/repository";
import { ExternalLink } from "@monitor/views/dashboard/components/external-link";
import type { DecisionRequests } from "@monitor/views/dashboard/hooks/use-decision-requests";
import { disabledWorkflowStatus, workflowEnableAction } from "@monitor/views/dashboard/lib/workflow-enablement";

import { DashboardTable, DashboardTableRow } from "./dashboard-table";

const stateLabel = (state: Workflow["state"]): string => {
  if (state === "disabled_inactivity") return "Disabled due to inactivity";

  if (state === "disabled_manually") return "Disabled manually";

  return state;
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
    const reenabled = disabledWorkflowStatus(dashboard, action, action && submissions[action.id]?.requestID);

    return reenabled === undefined ? [] : [{ workflow, reenabled }];
  });

  return (
    <section className="attention-panel" aria-labelledby="disabled-workflows-heading">
      <div className="section-heading">
        <h2 id="disabled-workflows-heading">Disabled workflows</h2>
      </div>
      <DashboardTable
        label="Disabled workflows"
        headings={["Repository", "Workflow", "Re-enabled?"]}
        emptyMessage="No disabled workflows."
      >
        {rows.map(({ workflow, reenabled }) => (
          <DashboardTableRow
            key={`${workflow.repo}:${workflow.path}`}
            tone="warning"
            label={stateLabel(workflow.state)}
          >
            <td>
              <strong>{repositoryName(workflow.repo)}</strong>
            </td>
            <td>
              <ExternalLink url={workflow.html_url} label={workflow.name || workflow.path} />
            </td>
            <td>
              <span className="workflow-enablement__mobile-label" aria-hidden="true">
                Re-enabled?{" "}
              </span>
              {reenabled}
            </td>
          </DashboardTableRow>
        ))}
      </DashboardTable>
    </section>
  );
};
