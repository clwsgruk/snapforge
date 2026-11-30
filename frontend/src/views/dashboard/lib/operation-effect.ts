import type { SnapshotOperation } from "@monitor/lib/dashboard-types";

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
