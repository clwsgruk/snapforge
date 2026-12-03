import { EmptyTableRow } from "@monitor/components/empty-state";
import { TableSurface } from "@monitor/components/table-surface";
import type { Workflow } from "@monitor/lib/dashboard-types";
import { repositoryName } from "@monitor/lib/repository";
import { ExternalLink } from "@monitor/views/dashboard/components/external-link";

const stateLabel = (state: string): string => {
  if (state === "disabled_inactivity") return "Disabled due to inactivity";

  if (state === "disabled_manually") return "Disabled manually";

  return state.charAt(0).toUpperCase() + state.slice(1).replaceAll("_", " ");
};

export const DisabledWorkflows = ({ workflows }: { workflows: Workflow[] }): React.JSX.Element => (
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
            <th>Status</th>
          </tr>
        </thead>
        <tbody>
          {workflows.map((workflow) => (
            <tr key={`${workflow.repo}:${workflow.path}`}>
              <td>
                <strong>{repositoryName(workflow.repo)}</strong>
              </td>
              <td>
                <ExternalLink url={workflow.html_url} label={workflow.name || workflow.path} />
              </td>
              <td>{stateLabel(workflow.state)}</td>
            </tr>
          ))}
          {workflows.length === 0 && <EmptyTableRow columns={3}>No disabled workflows.</EmptyTableRow>}
        </tbody>
      </table>
    </TableSurface>
  </section>
);
