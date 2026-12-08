import type { OperationReceipt, PendingSnapshotAction, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { receiptURL } from "@monitor/views/workflows/lib/operation-graph";

export const pullRequestEffectURL = (operation: SnapshotOperation): string | undefined => {
  const repository = operation.subject?.repository;

  if (!repository) return undefined;

  const urlPrefix = `https://github.com/${repository}/pull/`;

  const receipt = (operation.receipts ?? []).find(
    (candidate) =>
      candidate.effect === "pull-request" &&
      candidate.repository === repository &&
      candidate.url?.startsWith(urlPrefix) &&
      /^[0-9]+$/.test(candidate.url.slice(urlPrefix.length)),
  );

  if (receipt?.url) return receipt.url;

  const prefix = `pull request opened or reused: ${urlPrefix}`;

  if (!operation.reason?.startsWith(prefix)) return undefined;

  const number = operation.reason.slice(prefix.length);

  if (!/^[0-9]+$/.test(number)) return undefined;

  return `https://github.com/${repository}/pull/${number}`;
};

const commitSHA = /^[0-9a-f]{40}$/;

export const proposalStagingReceipt = (
  action: Pick<PendingSnapshotAction, "kind" | "review" | "operation_id" | "repository">,
  operation: Pick<SnapshotOperation, "id" | "kind" | "subject" | "receipts"> | undefined,
): OperationReceipt | undefined => {
  const review = action.review;

  const owningRepair =
    operation?.kind === "repair" &&
    operation.id === action.operation_id &&
    operation.subject?.repository === action.repository;

  if (!owningRepair || action.kind !== "proposal-approval" || !review) return undefined;

  if (!commitSHA.test(review.base_sha) || !commitSHA.test(review.staging_commit_sha)) return undefined;

  // The publisher records this exact comparison on the repair that produced the proposal.
  // Older staging receipts link to a mutable branch and remain available in operation history.
  const expected = `https://github.com/${review.staging_repository}/compare/${review.base_sha}...${review.staging_commit_sha}`;

  return operation.receipts?.find(
    (receipt) =>
      receipt.effect === "staging" &&
      receipt.repository === review.staging_repository &&
      receipt.url === expected &&
      receiptURL(receipt) === expected,
  );
};
