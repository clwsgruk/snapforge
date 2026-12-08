import { GitHubLink } from "@monitor/components/github-link";
import { StatusIndicator } from "@monitor/components/status-indicator";
import type { OperationPhase, OperationRun, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";

import { actionsJobURL, actionsRunURL, phasesForAttempt } from "./lib/operation-graph";
import { humanize, phaseTone } from "./lib/operation-presentation";

const runKey = (run: OperationRun): string => JSON.stringify([run.repository, run.run_id, run.run_attempt]);

function AttemptGroup({
  run,
  phases,
  rounds,
}: {
  run: OperationRun;
  phases: OperationPhase[];
  rounds: Map<OperationPhase, number[]>;
}): React.JSX.Element {
  const linked = new Set<string>();

  return (
    <section className="workflow-attempt">
      <div className="workflow-attempt__header">
        <code>{run.workflow}</code>
        <GitHubLink url={actionsRunURL(run)}>
          Run #{run.run_id} · attempt {run.run_attempt}
        </GitHubLink>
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
      <footer>{run.repository}</footer>
    </section>
  );
}

export function WorkflowRuns({ operation }: { operation: SnapshotOperation }): React.JSX.Element {
  const groups = new Map<string, { run: OperationRun; phases: OperationPhase[] }>();

  const rounds = new Map<OperationPhase, number[]>();

  for (const attempt of operation.attempts ?? []) {
    for (const phase of phasesForAttempt(operation, attempt)) {
      rounds.set(phase, [...(rounds.get(phase) ?? []), attempt.iteration]);
    }
  }

  for (const phase of operation.phases) {
    const key = runKey(phase.run);
    const group = groups.get(key) ?? { run: phase.run, phases: [] };

    group.phases.push(phase);
    groups.set(key, group);
  }

  const owner = operation.owner?.run;

  if (owner && !groups.has(runKey(owner))) groups.set(runKey(owner), { run: owner, phases: [] });

  return (
    <section>
      <h3>GitHub Actions</h3>
      {groups.size === 0 && <p>No Actions run linked.</p>}
      {[...groups].map(([key, group]) => (
        <AttemptGroup key={key} {...group} rounds={rounds} />
      ))}
    </section>
  );
}
