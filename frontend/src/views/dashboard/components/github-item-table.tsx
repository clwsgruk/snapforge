import { GitHubLink } from "@monitor/components/github-link";
import type { Issue, PullRequest } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { repositoryName } from "@monitor/lib/repository";

import { DashboardTable, DashboardTableRow } from "./dashboard-table";

type GitHubItemTableProps = { commentTimes: Record<string, string> } & (
  | { items: Issue[]; variant: "testing-issue" }
  | { items: PullRequest[]; variant: "pull-request" }
);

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
    <DashboardTable
      label={issues ? "Open testing issues" : "Open pull requests"}
      headings={[issues ? "Testing issue" : "Pull request", "Context", "Updated"]}
      emptyMessage={issues ? "No open testing issues." : "No open pull requests."}
    >
      {items.map((item) => {
        const repository = repositoryName(item.repo);
        const discussionURL = `https://github.com/${item.repo}/${issues ? "issues" : "pull"}/${item.number}`;
        const commentAt = item.url === discussionURL ? props.commentTimes[discussionURL] : undefined;

        return (
          <DashboardTableRow
            key={`${item.repo}:${item.number}`}
            label={item.status}
            tone={item.status === "draft" ? "warning" : "information"}
          >
            <td>
              <div className="github-workflow-table__identity">
                <strong>{repository}</strong>
                <span className="github-workflow-table__title">
                  <GitHubLink
                    aria-label={`Open ${issues ? "testing issue" : "pull request"} ${item.number} for ${repository}`}
                    className="app-link github-workflow-table__run-link"
                    url={item.url}
                    unavailable={null}
                  >
                    {item.title}
                  </GitHubLink>
                </span>
              </div>
            </td>
            <td className="github-workflow-table__reason">
              {item.context}
              {commentAt && (
                <div>
                  Comment recorded{" "}
                  <time dateTime={commentAt} title={commentAt}>
                    {relativeTime(commentAt)}
                  </time>
                </div>
              )}
            </td>
            <td>
              <div className="github-workflow-table__metadata">
                <span>#{item.number}</span>
                <small>{relativeTime(item.updatedAt)}</small>
              </div>
            </td>
          </DashboardTableRow>
        );
      })}
    </DashboardTable>
  );
};
