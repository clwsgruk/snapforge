import { EmptyTableRow } from "@monitor/components/empty-state";
import { StatusIndicator } from "@monitor/components/status-indicator";
import { TableSurface } from "@monitor/components/table-surface";
import type { Issue, PullRequest } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { repositoryName } from "@monitor/lib/repository";

type GitHubItemTableProps =
  | { items: Issue[]; variant: "testing-issue" }
  | { items: PullRequest[]; variant: "pull-request" };

type TableItem = {
  repo: string;
  number: number;
  title: string;
  url: string;
  context: string;
  updatedAt?: string;
  status: "draft" | "open";
};

export const GitHubItemTable = (props: GitHubItemTableProps): React.JSX.Element => {
  const issues = props.variant === "testing-issue";

  const items: TableItem[] = issues
    ? props.items.map((item) => ({
        ...item,
        context: `Issue #${item.number} tracks testing for ${repositoryName(item.repo)}.`,
        status: "open",
      }))
    : props.items.map((item) => ({
        ...item,
        context: `${item.headRefName ?? "proposed changes"} → ${item.baseRefName ?? "target branch"}`,
        status: item.isDraft ? "draft" : "open",
      }));

  return (
    <TableSurface className="github-workflow-table-shell">
      <table
        aria-label={issues ? "Open testing issues" : "Open pull requests"}
        className="monitor-table github-workflow-table github-item-table"
      >
        <colgroup>
          <col className="github-workflow-table__work" />
          <col className="github-workflow-table__context" />
          <col className="github-workflow-table__run" />
          <col className="github-workflow-table__status" />
        </colgroup>
        <thead>
          <tr>
            <th>{issues ? "Testing issue" : "Pull request"}</th>
            <th>Context</th>
            <th>Updated</th>
            <th className="github-workflow-table__status-cell">Status</th>
          </tr>
        </thead>
        <tbody>
          {items.length === 0 && (
            <EmptyTableRow columns={4}>{issues ? "No open testing issues." : "No open pull requests."}</EmptyTableRow>
          )}
          {items.map((item) => {
            const repository = repositoryName(item.repo);

            return (
              <tr key={`${item.repo}:${item.number}`}>
                <td data-heading={issues ? "Testing issue" : "Pull request"}>
                  <div className="github-workflow-table__identity">
                    <strong>{repository}</strong>
                    <span className="github-workflow-table__title">
                      <a
                        aria-label={`Open ${issues ? "testing issue" : "pull request"} ${item.number} for ${repository}`}
                        className="app-link github-workflow-table__run-link"
                        href={item.url}
                        rel="noopener noreferrer"
                        target="_blank"
                      >
                        {item.title}
                      </a>
                    </span>
                  </div>
                </td>
                <td className="github-workflow-table__reason" data-heading="Context">
                  {item.context}
                </td>
                <td data-heading="Updated">
                  <div className="github-workflow-table__metadata">
                    <span>#{item.number}</span>
                    <small>{relativeTime(item.updatedAt)}</small>
                  </div>
                </td>
                <td className="github-workflow-table__status-cell" data-heading="Status">
                  <StatusIndicator tone={item.status === "draft" ? "warning" : "information"} label={item.status} />
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </TableSurface>
  );
};
