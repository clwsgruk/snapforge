import type { ClassificationRevision, Dashboard, WorkflowRun } from "@monitor/lib/dashboard-types";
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

const runSources = (run: WorkflowRun): string[] => {
  if (run.run_attempt === undefined) return run.html_url ? [run.html_url] : [];

  const attempt = attemptURL(run.repo, run.id, run.run_attempt);

  if (!attempt) return [];

  // A legacy base link cannot identify which rerun produced the evidence.
  const legacy = run.run_attempt === 1 ? runURL(run.repo, run.id) : undefined;

  return legacy ? [attempt, legacy] : [attempt];
};

export const failureReason = (dashboard: Dashboard, run: WorkflowRun): string => {
  const sources = runSources(run);

  const finding = sources
    .map((url) =>
      dashboard.findings.find(
        (item) =>
          item.kind === "failed-run" &&
          item.status === "open" &&
          item.repository === run.repo &&
          item.source_url === url,
      ),
    )
    .find(Boolean);

  if (!finding) return conclusionReason(run);

  const classification = dashboard.classification_history
    .filter(
      (item) =>
        item.finding_id === finding.id &&
        item.repository === run.repo &&
        (item.source_url === undefined || sources.includes(item.source_url)),
    )
    .reduce<ClassificationRevision | undefined>(latestRevision, undefined);

  const observed = finding.summary.trim();
  const summary = classification?.summary.trim();

  if (!summary) return observed || conclusionReason(run);

  if (observed && classification?.disposition === "unknown" && observed !== summary)
    return `${observed.replace(/[.!?]?$/, ".")} ${summary}`;

  return summary;
};
