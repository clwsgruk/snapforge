import type { OperationReceipt } from "./dashboard-types";
import { attemptURL, positiveInteger, repositoryPattern } from "./github-run";
import { githubURL } from "./github-url";

export const receiptRunURL = (receipt: OperationReceipt): string | undefined => {
  const { effect, target_run: run, repository, url } = receipt;

  if (effect !== "rerun" && effect !== "cancel") return undefined;

  if (run?.repository !== repository || receipt.number || receipt.workflow_id) return undefined;

  return url === attemptURL(repository, run.run_id, run.run_attempt) ? url : undefined;
};

// Match the immutable effect identity before exposing a recorded URL. Staging
// also supports the branch links recorded before comparison URLs were published.
export const receiptURL = (receipt: OperationReceipt): string | undefined => {
  const { effect, repository, number, workflow_id, url } = receipt;

  if (effect === "rerun" || effect === "cancel") return receiptRunURL(receipt);

  if (!url || !repositoryPattern.test(repository) || receipt.target_run) return undefined;

  const root = `https://github.com/${repository}/`;

  if (!url.startsWith(root) || githubURL(url) !== url || /[?#]/.test(url)) return undefined;

  const path = url.slice(root.length);

  if (effect === "enable-workflow") {
    return !number &&
      positiveInteger(workflow_id) &&
      /^(?:actions\/workflows\/|blob\/.+\/\.github\/workflows\/)[^/]+\.ya?ml$/.test(path)
      ? url
      : undefined;
  }

  if (workflow_id) return undefined;

  if (effect === "staging") {
    return !number && /^(?:compare\/[0-9a-f]{40}\.\.\.[0-9a-f]{40}|tree\/.+)$/.test(path) ? url : undefined;
  }

  if (!positiveInteger(number)) return undefined;

  if (effect === "comment" && path === `issues/${number}`) return url;

  return (effect === "pull-request" || effect === "comment") && path === `pull/${number}` ? url : undefined;
};
