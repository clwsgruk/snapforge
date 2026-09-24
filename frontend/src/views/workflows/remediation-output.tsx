import { useId, useState } from "react";

import { StatusIndicator } from "@monitor/components/status-indicator";
import type { ActionItem, ExecutionArtifact, RemediationAttempt, RemediationRun } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { ArtifactReadiness } from "@monitor/views/workflows/artifact-readiness";
import { ArtifactResult } from "@monitor/views/workflows/artifact-result";
import { RepairResult } from "@monitor/views/workflows/repair-result";
import "@monitor/views/workflows/remediation-output.css";

const artifactSize = (size: number): string => {
  if (size < 1024) return `${size} B`;

  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KiB`;

  return `${(size / (1024 * 1024)).toFixed(1)} MiB`;
};

const presentation = (
  attempt: RemediationAttempt,
): {
  label: string;
  criticality: "success" | "error" | "information" | "warning";
} => {
  switch (attempt.status) {
    case "passed":
      return { label: "Validation passed", criticality: "success" };
    case "failed":
      return {
        label: attempt.validation.some((check) => check.status !== "passed") ? "Validation failed" : "Attempt failed",
        criticality: "error",
      };
    case "validating":
      return { label: "Validating", criticality: "information" };
    case "agent-running":
      return { label: "Agent in progress", criticality: "information" };
    case "cancelled":
      return { label: "Cancelled", criticality: "warning" };
    case "no-change":
      return { label: "No patch produced", criticality: "information" };
    default:
      return { label: "Validation not confirmed", criticality: "information" };
  }
};

const attemptReason = (attempt: RemediationAttempt): string => {
  const failed = attempt.validation.find((check) => check.status !== "passed");

  if (failed) return failed.diagnostic || `${failed.name}: ${failed.status}`;

  if (attempt.status === "passed") return "Recorded validation checks passed.";

  if (attempt.status === "validating") return "Validation is in progress; this patch is not yet validated.";

  if (attempt.status === "agent-running") return "The agent is preparing its result.";

  if (attempt.status === "no-change") return "This attempt did not produce a patch.";

  if (attempt.status === "cancelled") return "This attempt was cancelled.";

  if (attempt.status === "failed")
    return "This attempt stopped before complete validation evidence was recorded. Review the technical execution below.";

  return "Validation evidence is not available for this attempt.";
};

const ArtifactList = ({
  artifacts,
  expanded,
  initiallyOpen = false,
}: {
  artifacts: ExecutionArtifact[];
  expanded: boolean;
  initiallyOpen?: boolean;
}): React.JSX.Element => (
  <div className="attempt-artifact-list">
    {artifacts.map((artifact, index) => (
      <ArtifactResult
        key={`${artifact.id}-${index}`}
        artifact={artifact}
        size={artifactSize(artifact.size)}
        workspace={expanded}
        initiallyOpen={initiallyOpen && artifacts.length === 1}
      />
    ))}
  </div>
);

const AttemptArtifacts = ({
  attempt,
  expanded,
}: {
  attempt: RemediationAttempt;
  expanded: boolean;
}): React.JSX.Element => {
  const [tab, setTab] = useState("patch");
  const id = useId();

  const tabs = [
    { key: "patch", label: "Patch" },
    { key: "validation", label: "Validation" },
    { key: "agent-log", label: "Agent log" },
  ];

  const artifacts = attempt.artifacts.filter((artifact) => artifact.kind === tab);
  const linkedLogs = new Set(attempt.validation.flatMap((check) => check.logs.map((log) => log.id)));

  const otherLogs = attempt.artifacts.filter(
    (artifact) => artifact.kind === "validation-log" && !linkedLogs.has(artifact.id),
  );

  return (
    <div className="attempt-artifacts">
      <div className="attempt-tabs" role="tablist" aria-label={`Attempt ${attempt.number} artifacts`}>
        {tabs.map((item, index) => (
          <button
            key={item.key}
            type="button"
            role="tab"
            id={`${id}-${item.key}`}
            aria-controls={`${id}-panel`}
            aria-selected={tab === item.key}
            tabIndex={tab === item.key ? 0 : -1}
            onClick={() => setTab(item.key)}
            onKeyDown={(event) => {
              if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)) return;

              event.preventDefault();

              let next = (index + (event.key === "ArrowRight" ? 1 : tabs.length - 1)) % tabs.length;

              if (event.key === "Home") next = 0;

              if (event.key === "End") next = tabs.length - 1;

              setTab(tabs[next].key);
              document.getElementById(`${id}-${tabs[next].key}`)?.focus();
            }}
          >
            {item.label}
          </button>
        ))}
      </div>
      <div
        className="attempt-artifact-panel"
        id={`${id}-panel`}
        role="tabpanel"
        aria-labelledby={`${id}-${tab}`}
        tabIndex={0}
      >
        <p className="attempt-artifact-caption">
          Attempt {attempt.number}
          {tab === "patch" ? " · Complete patch against the recorded base" : ""}
        </p>
        {tab === "validation" && (
          <>
            {attempt.validation.length === 0 && <p className="muted">{attemptReason(attempt)}</p>}
            {otherLogs.length > 0 && <ArtifactList artifacts={otherLogs} expanded={expanded} />}
            {attempt.validation.map((check, index) => (
              <section className="attempt-check" key={`${check.name}-${index}`}>
                <div className="attempt-check-heading">
                  <strong>{check.name}</strong>
                  <StatusIndicator tone={check.status === "passed" ? "success" : "error"} label={check.status} />
                </div>
                {check.diagnostic && <p>{check.diagnostic}</p>}
                {check.logs.length > 0 ? (
                  <ArtifactList artifacts={check.logs} expanded={expanded} />
                ) : (
                  <p className="muted">No retained command logs.</p>
                )}
              </section>
            ))}
          </>
        )}
        {tab !== "validation" &&
          (artifacts.length > 0 ? (
            <ArtifactList key={`${attempt.number}-${tab}`} artifacts={artifacts} expanded={expanded} initiallyOpen />
          ) : (
            <p className="muted">
              {tab === "patch" ? "No retained patch for this attempt." : "No retained agent log for this attempt."}
            </p>
          ))}
      </div>
    </div>
  );
};

const AttemptPanel = ({
  attempt,
  latest,
  run,
  expanded,
}: {
  attempt: RemediationAttempt;
  latest: boolean;
  run: RemediationRun;
  expanded: boolean;
}): React.JSX.Element => {
  const status = presentation(attempt);
  const submitted = latest && attempt.status === "passed" && run.execution.outcome === "pull-request-submitted";
  let heading = submitted ? "Final result" : "Latest result";
  let eyebrow = submitted ? "Output used for the pull request" : "Current output";

  if (!latest) {
    heading = `Attempt ${attempt.number}`;
    eyebrow = "Earlier attempt · Superseded";
  }

  const agentResult = attempt.artifacts.find((artifact) => artifact.kind === "agent-log");

  return (
    <div className="attempt-panel">
      <section className={`attempt-result attempt-result--${status.criticality}`}>
        <span className="eyebrow">{eyebrow}</span>
        <div className="attempt-result-heading">
          <h5>{heading}</h5>
          <StatusIndicator tone={status.criticality} label={status.label} />
        </div>
        {agentResult && <RepairResult artifact={agentResult} />}
        <p className="attempt-reason">{attemptReason(attempt)}</p>
        <dl className="attempt-facts">
          <div>
            <dt>Agent attempt</dt>
            <dd>
              {attempt.number} of {run.attempts.length}
            </dd>
          </div>
          <div>
            <dt>{attempt.completed_at ? "Completed" : "Started"}</dt>
            <dd title={attempt.completed_at || attempt.started_at}>
              {attempt.completed_at || attempt.started_at
                ? relativeTime(attempt.completed_at || attempt.started_at)
                : "Not recorded"}
            </dd>
          </div>
          <div>
            <dt>Recorded checks</dt>
            <dd>
              {attempt.validation.length > 0
                ? `${attempt.validation.filter((check) => check.status === "passed").length} of ${attempt.validation.length} passed`
                : "No results yet"}
            </dd>
          </div>
        </dl>
      </section>
      <AttemptArtifacts attempt={attempt} expanded={expanded} />
    </div>
  );
};

const HistoricalAttempt = ({
  attempt,
  run,
}: {
  attempt: RemediationAttempt;
  run: RemediationRun;
}): React.JSX.Element => {
  const [open, setOpen] = useState(false);

  return (
    <details className="attempt-history-item" onToggle={(event) => setOpen(event.currentTarget.open)}>
      <summary>
        <strong>Attempt {attempt.number}</strong>
        <span>{presentation(attempt).label}</span>
      </summary>
      {open && <AttemptPanel attempt={attempt} latest={false} run={run} expanded={false} />}
    </details>
  );
};

export const RemediationOutput = ({
  run,
  expanded,
  actions,
}: {
  run: RemediationRun;
  expanded: boolean;
  actions: ActionItem[];
}): React.JSX.Element | null => {
  const [selected, setSelected] = useState<number | null>(null);
  const latest = run.attempts.at(-1);

  if (!latest) return null;

  const attempt = (expanded && run.attempts.find((item) => item.number === selected)) || latest;
  const earlier = run.attempts.slice(0, -1);

  const latestLabel =
    latest.status === "passed" && run.execution.outcome === "pull-request-submitted" ? "Final" : "Latest";

  return (
    <div className="remediation-output">
      {attempt.number === latest.number && (
        <ArtifactReadiness actions={actions} artifacts={latest.artifacts} execution={run.execution} />
      )}
      {run.execution.outcome === "validation-failed" && (
        <p className="attempt-outcome">
          No validated patch · Remediation stopped after {run.attempts.length} attempts.
        </p>
      )}
      <div className={expanded ? "attempt-workspace" : "attempt-flyout"}>
        {expanded && (
          <nav className="attempt-navigation" aria-label="Agent attempt history">
            <h5>Attempt history</h5>
            <p className="muted">Oldest first</p>
            {run.attempts.map((item) => (
              <button
                type="button"
                key={item.number}
                aria-current={attempt.number === item.number ? "step" : undefined}
                onClick={() => setSelected(item.number === latest.number ? null : item.number)}
              >
                <strong>
                  Attempt {item.number}
                  {item.number === latest.number ? ` · ${latestLabel}` : ""}
                </strong>
                <span>{presentation(item).label}</span>
              </button>
            ))}
          </nav>
        )}
        <div className="attempt-main">
          {attempt.number !== latest.number && (
            <div className="attempt-older-notice">
              <span>Viewing superseded output.</span>
              <button className="inline-link" type="button" onClick={() => setSelected(null)}>
                Back to latest result
              </button>
            </div>
          )}
          <AttemptPanel attempt={attempt} latest={attempt.number === latest.number} run={run} expanded={expanded} />
          {!expanded && earlier.length > 0 && (
            <details className="attempt-history">
              <summary>Earlier attempts · {earlier.length}</summary>
              <p className="muted">Oldest first. Each attempt includes its own patch, validation and agent log.</p>
              {earlier.map((item) => (
                <HistoricalAttempt key={item.number} attempt={item} run={run} />
              ))}
            </details>
          )}
        </div>
      </div>
    </div>
  );
};
