import { AppLink } from "@monitor/app/router";
import { StatusIndicator } from "@monitor/components/status-indicator";
import type {
  ActionItem,
  ClassificationRevision,
  Execution,
  ExecutionDetail,
  Finding,
} from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { executionOutcomeText } from "@monitor/views/workflows/execution-descriptions";
import { conciseExecutionError } from "@monitor/views/workflows/execution-error";
import { descendantExecutions } from "@monitor/views/workflows/lib/execution-tree";
import { WorkflowFacts } from "@monitor/views/workflows/workflow-facts";
import "@monitor/views/workflows/repository-case-summary.css";

type CaseFinding = Pick<Finding, "id" | "status" | "summary" | "source_url">;

type RepositoryCaseSummaryProps = {
  actions: ActionItem[];
  classifications: ClassificationRevision[];
  detail: ExecutionDetail;
  executions: Execution[];
  findings: Finding[];
};

const isRecord = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null;

const publishedFindings = (detail: ExecutionDetail): CaseFinding[] => {
  const output = detail.steps.find((step) => step.name === "publish-repository-findings")?.output;

  if (!Array.isArray(output)) return [];

  return output.flatMap((item) => {
    if (!isRecord(item) || !isRecord(item.finding)) return [];

    const finding = item.finding;

    if (typeof finding.id !== "string" || typeof finding.summary !== "string") return [];

    return [
      {
        id: finding.id,
        status:
          finding.status === "resolved" || finding.status === "superseded" || finding.status === "open"
            ? finding.status
            : "open",
        summary: finding.summary,
        source_url: typeof finding.source_url === "string" ? finding.source_url : undefined,
      },
    ];
  });
};

const humanize = (value: string): string => {
  const words = value.replaceAll(/[._-]+/g, " ");

  return words ? words[0].toUpperCase() + words.slice(1) : value;
};

const active = (status: Execution["status"]): boolean => ["queued", "retrying", "running"].includes(status);

const lastWithOutcome = (executions: Execution[]): Execution | undefined =>
  executions.reduceRight<Execution | undefined>(
    (result, execution) => result ?? (execution.outcome ? execution : undefined),
    undefined,
  );

const representativeExecution = (root: Execution | undefined, descendants: Execution[]): Execution | undefined =>
  descendants.find((execution) => execution.status === "failed" || execution.status === "cancelled") ??
  descendants.find((execution) => active(execution.status)) ??
  lastWithOutcome(descendants) ??
  (root?.outcome ? root : undefined) ??
  descendants.at(-1) ??
  root;

const outcomePresentation = (
  execution: Execution | undefined,
  action: ActionItem | undefined,
): { criticality: "error" | "information" | "success" | "warning"; label: string } => {
  if (action?.state === "pending") return { criticality: "warning", label: "Needs decision" };

  if (!execution) return { criticality: "information", label: "Finding recorded" };

  if (execution.status === "failed") {
    if (execution.kind === "remediation") return { criticality: "error", label: "Remediation failed" };

    if (execution.kind === "automatic-rerun") return { criticality: "error", label: "Rerun failed" };

    return { criticality: "error", label: "Follow-up failed" };
  }

  if (execution.status === "cancelled") return { criticality: "warning", label: "Follow-up cancelled" };

  if (active(execution.status)) {
    if (execution.kind === "remediation") return { criticality: "information", label: "Remediation in progress" };

    return { criticality: "information", label: "Follow-up in progress" };
  }

  if (execution.kind === "github-fyi")
    return { criticality: "information", label: `FYI ${executionOutcomeText(execution)}` };

  if (execution.outcome) return { criticality: "success", label: humanize(execution.outcome) };

  return { criticality: "success", label: "Follow-up complete" };
};

const latestClassification = (
  findingID: string,
  classifications: ClassificationRevision[],
): ClassificationRevision | undefined =>
  classifications
    .filter((classification) => classification.finding_id === findingID)
    .reduce<ClassificationRevision | undefined>(
      (latest, classification) => (!latest || classification.revision > latest.revision ? classification : latest),
      undefined,
    );

const latestAction = (findingID: string, actions: ActionItem[]): ActionItem | undefined =>
  actions
    .filter((action) => action.finding_id === findingID)
    .reduce<ActionItem | undefined>(
      (latest, action) => (!latest || action.created_at > latest.created_at ? action : latest),
      undefined,
    );

const classificationLabel = (classification: ClassificationRevision): string => {
  let authority = "awaiting review";

  if (classification.authoritative) authority = "authoritative";

  if (classification.classifier_id.startsWith("human:")) authority = "operator confirmed";

  const disposition =
    classification.disposition === "non-transient" ? "Non-transient" : humanize(classification.disposition);

  return `${disposition} · ${authority}`;
};

export const RepositoryCaseSummary = ({
  actions,
  classifications,
  detail,
  executions,
  findings,
}: RepositoryCaseSummaryProps): React.JSX.Element => {
  const descendants = descendantExecutions(detail.id, executions);

  const findingExecutions = descendants.filter(
    (execution) => execution.parent_id === detail.id && execution.finding_id,
  );

  const published = publishedFindings(detail);

  const findingIDs = [
    ...new Set([
      ...published.map((finding) => finding.id),
      ...findingExecutions.flatMap((item) => item.finding_id ?? []),
    ]),
  ];

  const cases = findingIDs.map((findingID) => {
    const stored = findings.find((finding) => finding.id === findingID);
    const observed = published.find((finding) => finding.id === findingID);
    const finding = stored ?? observed ?? { id: findingID, status: "open" as const, summary: "Repository finding" };
    const execution = findingExecutions.find((candidate) => candidate.finding_id === findingID);
    const related = execution ? descendantExecutions(execution.id, executions) : [];
    const representative = representativeExecution(execution, related);
    const classification = latestClassification(findingID, classifications);
    const action = latestAction(findingID, actions);

    return { action, classification, finding, representative };
  });

  if (cases.length === 0) {
    const failed = detail.status === "failed" || detail.status === "cancelled";
    const complete = detail.status === "succeeded";
    let title = "Repository inspection in progress";
    let label = "In progress";
    let summary = "Findings are not available until the repository inspection completes.";

    if (failed) {
      title = "Repository inspection failed";
      label = detail.status === "cancelled" ? "Cancelled" : "Failed";
      summary = "The repository inspection did not complete.";
    } else if (complete) {
      title = "No findings";
      label = "Quiet";
      summary = "The repository was inspected and needed no follow-up work.";
    } else if (detail.status === "queued") {
      title = "Repository inspection queued";
      label = "Queued";
    } else if (detail.status === "unknown") {
      title = "Repository inspection status unavailable";
      label = "Unknown";
      summary = "No completed inspection result is available.";
    }

    const criticality = failed ? "error" : "information";

    return (
      <section className={`repository-case repository-case--${complete ? "quiet" : criticality}`}>
        <div className="repository-case__heading">
          <div>
            <span className="eyebrow">Repository outcome</span>
            <h4>{title}</h4>
          </div>
          <StatusIndicator tone={complete ? "success" : criticality} label={label} />
        </div>
        <p>{detail.error ? conciseExecutionError(detail.error) : summary}</p>
      </section>
    );
  }

  return (
    <section className="repository-cases" aria-labelledby="repository-outcome-heading">
      <h4 id="repository-outcome-heading">Repository outcome</h4>
      {cases.map(({ action, classification, finding, representative }) => {
        const outcome = outcomePresentation(representative, action);

        const reason = representative?.error
          ? conciseExecutionError(representative.error)
          : (classification?.summary ?? action?.summary ?? "Snapforge recorded this finding for follow-up.");

        return (
          <article className={`repository-case repository-case--${outcome.criticality}`} key={finding.id}>
            <div className="repository-case__heading">
              <h5>{finding.summary}</h5>
              <StatusIndicator tone={outcome.criticality} label={outcome.label} />
            </div>
            <p>{reason}</p>
            <WorkflowFacts className="repository-case__facts">
              {classification && (
                <div>
                  <dt>Classification</dt>
                  <dd>{classificationLabel(classification)}</dd>
                </div>
              )}
              <div>
                <dt>Finding</dt>
                <dd>{humanize(finding.status)}</dd>
              </div>
              {action && (
                <div>
                  <dt>Decision</dt>
                  <dd>{humanize(action.state)}</dd>
                </div>
              )}
              {representative && (
                <div>
                  <dt>Updated</dt>
                  <dd>{relativeTime(representative.updated_at)}</dd>
                </div>
              )}
            </WorkflowFacts>
            <div className="repository-case__links">
              {finding.source_url && (
                <a className="app-link" href={finding.source_url} rel="noreferrer" target="_blank">
                  View source on GitHub
                </a>
              )}
              {action?.state === "pending" && <AppLink href="/">Review and decide</AppLink>}
            </div>
            {classification && classification.evidence.length > 0 && (
              <details className="repository-case__evidence">
                <summary>Classification evidence</summary>
                <ul>
                  {classification.evidence.map((item) => (
                    <li key={item}>{item}</li>
                  ))}
                </ul>
              </details>
            )}
          </article>
        );
      })}
    </section>
  );
};
