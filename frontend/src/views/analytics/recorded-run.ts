import { positiveInteger } from "@monitor/lib/github-run";

// Recorded sources may include .github or _project. Generating a new attempt URL
// follows the narrower repository contract in internal/observation/run_url.go.
const sourcePath =
  /^https:\/\/github\.com\/([A-Za-z0-9][A-Za-z0-9_.-]*)\/([A-Za-z0-9_.-]+)\/actions\/runs\/([1-9][0-9]*)(?:\/attempts\/([1-9][0-9]*))?$/;

// Older findings can identify a run without recording the attempt number.
export const recordedRun = (repository: string, url?: string): { url: string; label: string } | undefined => {
  if (!url) return undefined;

  const match = sourcePath.exec(url);

  if (!match || match[0] !== url) return undefined;

  const [, owner, name, id, attempt] = match;

  if (repository !== `${owner}/${name}` || name === "." || name === "..") return undefined;

  if (!positiveInteger(Number(id))) return undefined;

  if (attempt && !positiveInteger(Number(attempt))) return undefined;

  return { url, label: attempt ? `Run #${id} · attempt ${attempt}` : `Run #${id}` };
};
