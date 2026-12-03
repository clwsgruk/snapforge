import type { ClassificationRevision, Dashboard, Finding, WorkflowRun } from "@monitor/lib/dashboard-types";
import { attemptURL, runURL } from "@monitor/lib/github-run";

const latestRevision = (
  current: ClassificationRevision | undefined,
  candidate: ClassificationRevision,
): ClassificationRevision => {
  if (!current || candidate.revision > current.revision) return candidate;

  if (candidate.revision === current.revision && Date.parse(candidate.created_at) > Date.parse(current.created_at))
    return candidate;

  return current;
};

const conclusionReason = (run: WorkflowRun): string => {
  switch (run.conclusion) {
    case "cancelled":
      return "GitHub Actions cancelled the run before it completed.";
    case "timed_out":
      return "The run exceeded its GitHub Actions time limit.";
    case "startup_failure":
      return "GitHub Actions could not start the workflow.";
    case "action_required":
      return "GitHub Actions requires operator intervention.";
    case undefined:
    default:
      return `GitHub Actions reported a failure in ${run.name}. Open the run to inspect its jobs.`;
  }
};

const runFinding = (findings: Finding[], run: WorkflowRun): Finding | undefined => {
  const base = runURL(run.repo, run.id);
  const attempt = attemptURL(run.repo, run.id, run.run_attempt);

  const find = (url: string | undefined): Finding | undefined =>
    url
      ? findings.find(
          (item) =>
            item.kind === "failed-run" &&
            item.status === "open" &&
            item.repository === run.repo &&
            item.source_url === url,
        )
      : undefined;

  // A legacy base link cannot identify which rerun produced the evidence.
  if (attempt) return find(attempt) ?? (run.run_attempt === 1 ? find(base) : undefined);

  if (run.run_attempt !== undefined) return undefined;

  return find(run.html_url);
};

export const failureReason = (dashboard: Dashboard, run: WorkflowRun): string => {
  const finding = runFinding(dashboard.findings, run);

  if (!finding) return conclusionReason(run);

  const classification = dashboard.classification_history
    .filter((item) => item.finding_id === finding.id && item.repository === run.repo)
    .reduce<ClassificationRevision | undefined>(latestRevision, undefined);

  const observed = finding.summary.trim();
  const summary = classification?.summary.trim();

  if (!summary) return observed || conclusionReason(run);

  if (observed && classification?.disposition === "unknown" && observed !== summary)
    return `${observed.replace(/[.!?]?$/, ".")} ${summary}`;

  return summary;
};
