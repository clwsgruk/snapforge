import type { ComponentProps, ReactElement } from "react";

import { GitHubLink } from "@monitor/components/github-link";
import { StatusIndicator } from "@monitor/components/status-indicator";
import { TableSurface } from "@monitor/components/table-surface";
import { humanize } from "@monitor/views/workflows/lib/operation-presentation";
import "@monitor/views/dashboard/components/dashboard-table.css";

type DashboardTableProps = {
  label: string;
  headings: [string, string, string];
  children: ReactElement[];
};

export const DashboardTable = ({ label, headings, children }: DashboardTableProps): React.JSX.Element => (
  <TableSurface className="dashboard-table-shell">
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

export const DashboardIdentityCell = ({
  repository,
  title,
  url,
  linkLabel,
}: {
  repository: string;
  title: string;
  url?: string;
  linkLabel: string;
}): React.JSX.Element => (
  <td>
    <div className="dashboard-table__identity">
      <strong>{repository}</strong>
      <GitHubLink url={url} aria-label={`${title}, ${linkLabel}`} unavailable={null}>
        {title}
      </GitHubLink>
    </div>
  </td>
);

export const DashboardMetadataCell = ({ value, detail }: { value: string; detail: string }): React.JSX.Element => (
  <td>
    <div className="dashboard-table__metadata">
      <span>{value}</span>
      <small>{detail}</small>
    </div>
  </td>
);
