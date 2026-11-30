import type { SnapshotOperation } from "@monitor/lib/dashboard-types";

export const pullRequestEffectURL = (operation: SnapshotOperation): string | undefined => {
  const repository = operation.subject?.repository;
  const prefix = `pull request opened or reused: https://github.com/${repository}/pull/`;

  if (!repository || !operation.reason?.startsWith(prefix)) return undefined;

  const number = operation.reason.slice(prefix.length);

  if (!/^[0-9]+$/.test(number)) return undefined;

  return `https://github.com/${repository}/pull/${number}`;
};
