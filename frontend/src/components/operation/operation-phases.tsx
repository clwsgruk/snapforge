import { Timeline } from "@canonical/react-ds-global";

import { GitHubLink } from "@monitor/components/github-link";
import { StatusIndicator } from "@monitor/components/status-indicator";
import type { OperationPhase, OperationRun, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { humanize, relativeTime } from "@monitor/lib/format";
import { phaseTone } from "@monitor/lib/operation-presentation";
import { actionsJobURL, actionsRunURL, workflowAttempts } from "@monitor/lib/workflow-runs";

import { phasesForAttempt } from "./operation-graph";

function AttemptGroup({
  run,
  phases,
  rounds,
  showRepository,
}: {
  showRepository: boolean;
  run: OperationRun;
  phases: OperationPhase[];
  rounds: Map<OperationPhase, number[]>;
}): React.JSX.Element {
  const linked = new Set<string>();

  return (
    <Timeline.Event role="listitem" className="workflow-attempt">
      <div className="workflow-attempt__header">
        <GitHubLink url={actionsRunURL(run)}>
          Run #{run.run_id} · attempt {run.run_attempt}
        </GitHubLink>
        <code>
          {showRepository && `${run.repository} / `}
          {run.workflow}
        </code>
      </div>

      <ol>
        {phases.map((phase, index) => {
          const url = actionsJobURL(phase);
          const first = url && !linked.has(url);

          if (url) linked.add(url);

          const time = phase.completed_at ?? phase.started_at;
          const iterations = phase.iteration ? [phase.iteration] : (rounds.get(phase) ?? []);
          const roundLabel = iterations.length === 1 ? "Round" : "Rounds";

          const metadata = [!first && phase.job, iterations.length > 0 && `${roundLabel} ${iterations.join(", ")}`]
            .filter(Boolean)
            .join(" · ");

          return (
            <li key={index}>
              <div className="workflow-phase__label">
                <strong>{humanize(phase.name)}</strong>
                {first && <GitHubLink url={url}>{phase.job} job log</GitHubLink>}
              </div>
              <div className="workflow-phase__status">
                <StatusIndicator tone={phaseTone(phase.status)} label={humanize(phase.status)} />
                <small>
                  {metadata}
                  {metadata && time && " · "}
                  {time && (
                    <time dateTime={time} title={time}>
                      {phase.completed_at ? "Completed" : "Started"} {relativeTime(time)}
                    </time>
                  )}
                </small>
              </div>
            </li>
          );
        })}
      </ol>
    </Timeline.Event>
  );
}

export function WorkflowRuns({ operation }: { operation: SnapshotOperation }): React.JSX.Element {
  const groups = workflowAttempts(operation);
  const rounds = new Map<OperationPhase, number[]>();
  const repositories = new Set(groups.map(({ run }) => run.repository));

  for (const attempt of operation.attempts ?? []) {
    for (const phase of phasesForAttempt(operation, attempt)) {
      rounds.set(phase, [...(rounds.get(phase) ?? []), attempt.iteration]);
    }
  }

  return (
    <section aria-label="GitHub Actions">
      <h3>GitHub Actions</h3>
      {groups.length === 0 ? (
        <p>No Actions run linked.</p>
      ) : (
        <Timeline className="workflow-timeline">
          <Timeline.Content role="list" aria-label="Workflow runs, newest first">
            {groups.map(({ key, run, phases }) => (
              <AttemptGroup
                key={key}
                run={run}
                phases={phases}
                rounds={rounds}
                showRepository={repositories.size > 1}
              />
            ))}
          </Timeline.Content>
        </Timeline>
      )}
      {repositories.size === 1 && <small className="workflow-repository">{groups[0].run.repository}</small>}
    </section>
  );
}
