import type { ApprovalReview } from "@monitor/lib/dashboard-types";
import { ExternalLink } from "@monitor/views/dashboard/components/external-link";

type ApprovalEvidenceProps = { review?: ApprovalReview; executionID?: string; failureURL?: string };

export const ApprovalEvidence = ({ review, executionID, failureURL }: ApprovalEvidenceProps): React.JSX.Element => (
  <section className="approval-evidence" aria-label="Review proposed changes">
    <h4>Review proposed changes</h4>
    <div className="approval-evidence__links">
      {review?.failure_url || failureURL ? (
        <ExternalLink url={review?.failure_url || failureURL} label="View failed GitHub run" />
      ) : (
        <span className="control-help">Failed attempt unavailable</span>
      )}
      {review?.compare_url && <ExternalLink url={review.compare_url} label="Compare changes with upstream" />}
      {executionID && (
        <a className="app-link" href={`/workflows/operations/${encodeURIComponent(executionID)}`}>
          Review patch and logs
        </a>
      )}
    </div>
    {review ? (
      <>
        <dl className="approval-evidence__details">
          <div>
            <dt>Upstream base</dt>
            <dd>
              <ExternalLink url={review.base_commit_url} label={review.base_sha.slice(0, 12)} />
            </dd>
          </div>
          <div>
            <dt>Proposed commit</dt>
            <dd>
              <ExternalLink url={review.staged_commit_url} label={review.staging_commit_sha.slice(0, 12)} />
            </dd>
          </div>
          <div>
            <dt>Proposed branch</dt>
            <dd>
              <ExternalLink url={review.branch_url} label={`${review.staging_repository}:${review.staging_branch}`} />
            </dd>
          </div>
        </dl>
        <p className="control-help">
          Validation passed for this proposal. The comparison is pinned to these commits; the branch may move. Approval
          opens a pull request against upstream. It does not merge it.
        </p>
      </>
    ) : (
      <p className="notification caution" role="status">
        Proposal review details are unavailable. Approval is disabled until the exact changes can be reviewed.
      </p>
    )}
  </section>
);
