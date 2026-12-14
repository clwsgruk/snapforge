import { AppLink, openHistoryRow } from "@monitor/app/router";
import type { Issue, PullRequest } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { repositoryName } from "@monitor/lib/repository";

import { DashboardIdentityCell, DashboardMetadataCell, DashboardTable, DashboardTableRow } from "./dashboard-table";

type GitHubItemTableProps = { commentTimes: Record<string, string> } & (
  | { items: Issue[]; variant: "testing-issue" }
  | { items: PullRequest[]; variant: "pull-request"; repairLinks: Map<string, string> }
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
    >
      {items.map((item) => {
        const repository = repositoryName(item.repo);
        const discussionURL = `https://github.com/${item.repo}/${issues ? "issues" : "pull"}/${item.number}`;
        const repair = !issues && item.url === discussionURL && props.repairLinks.get(discussionURL);
        const commentAt = item.url === discussionURL ? props.commentTimes[discussionURL] : undefined;

        return (
          <DashboardTableRow
            key={`${item.repo}:${item.number}`}
            label={item.status}
            tone={item.status === "draft" ? "warning" : "information"}
          >
            <DashboardIdentityCell
              repository={repository}
              title={item.title}
              url={item.url}
              linkLabel={`Open ${issues ? "testing issue" : "pull request"} ${item.number} for ${repository}`}
            />
            <td className="dashboard-table__context">
              {repair ? (
                <AppLink className="app-link" followHref={openHistoryRow} href={repair}>
                  View repair evidence
                </AppLink>
              ) : (
                item.context
              )}
              {commentAt && (
                <div>
                  Comment recorded{" "}
                  <time dateTime={commentAt} title={commentAt}>
                    {relativeTime(commentAt)}
                  </time>
                </div>
              )}
            </td>
            <DashboardMetadataCell value={`#${item.number}`} detail={relativeTime(item.updatedAt)} />
          </DashboardTableRow>
        );
      })}
    </DashboardTable>
  );
};
