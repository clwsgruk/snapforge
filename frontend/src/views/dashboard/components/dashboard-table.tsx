import type { ComponentProps, ReactElement } from "react";

import { EmptyState } from "@monitor/components/empty-state";
import { StatusIndicator } from "@monitor/components/status-indicator";
import { TableSurface } from "@monitor/components/table-surface";
import { humanize } from "@monitor/views/workflows/lib/operation-presentation";
import "@monitor/views/dashboard/components/dashboard-table.css";

type DashboardTableProps = {
  label: string;
  headings: [string, string, string];
  emptyMessage: string;
  children: ReactElement[];
};

export const DashboardTable = ({ label, headings, emptyMessage, children }: DashboardTableProps): React.JSX.Element => (
  <TableSurface className="dashboard-table-shell">
    {children.length === 0 ? (
      <EmptyState>{emptyMessage}</EmptyState>
    ) : (
      <table className="monitor-table dashboard-table" aria-label={label}>
        <thead>
          <tr>
            {headings.map((heading) => (
              <th key={heading} scope="col">
                {heading}
              </th>
            ))}
            <th scope="col">Status</th>
          </tr>
        </thead>
        <tbody>{children}</tbody>
      </table>
    )}
  </TableSurface>
);

type DashboardTableRowProps = ComponentProps<typeof StatusIndicator> & {
  children: [ReactElement, ReactElement, ReactElement];
};

export const DashboardTableRow = ({ children, label, tone }: DashboardTableRowProps): React.JSX.Element => (
  <tr>
    {children}
    <td>
      <StatusIndicator label={humanize(label)} tone={tone} />
    </td>
  </tr>
);
