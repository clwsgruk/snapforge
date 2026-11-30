import { StatusIndicator } from "@monitor/components/status-indicator";
import type { OperationPhase } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { actionsJobURL, actionsRunURL } from "@monitor/views/workflows/lib/operation-graph";
import { humanize, phaseTone } from "@monitor/views/workflows/lib/operation-presentation";
import { OperationLink } from "@monitor/views/workflows/operation-link";

export const PhaseList = ({
  phases,
  compact = false,
}: {
  phases: OperationPhase[];
  compact?: boolean;
}): React.JSX.Element => (
  <ol className={`operation-phase-list${compact ? " operation-phase-list--compact" : ""}`}>
    {phases.map((phase, index) => {
      const timing = phase.completed_at ?? phase.started_at;
      const key = `${phase.run.run_id}:${phase.run.run_attempt}:${phase.run.job_id ?? "run"}:${phase.name}:${index}`;

      return (
        <li className={`operation-phase operation-phase--${phaseTone(phase.status)}`} key={key}>
          <span className="operation-phase__marker" aria-hidden="true" />
          <div className="operation-phase__content">
            <div className="operation-phase__heading">
              <strong>{humanize(phase.name)}</strong>
              <StatusIndicator tone={phaseTone(phase.status)} label={humanize(phase.status)} />
            </div>
            <small>
              {phase.job} · {phase.run.workflow} · run {phase.run.run_id}, attempt {phase.run.run_attempt}
              {phase.iteration ? ` · repair attempt ${phase.iteration}` : ""}
            </small>
            <div className="operation-phase__links">
              <OperationLink url={actionsJobURL(phase)}>
                Open Actions job
                <span className="monitor-visually-hidden">
                  : {phase.name}, run {phase.run.run_id} attempt {phase.run.run_attempt}
                </span>
              </OperationLink>
              <OperationLink url={actionsRunURL(phase.run)}>
                Open run attempt
                <span className="monitor-visually-hidden">
                  : {phase.name}, run {phase.run.run_id} attempt {phase.run.run_attempt}
                </span>
              </OperationLink>
            </div>
            {timing && (
              <time dateTime={timing} title={timing}>
                {phase.completed_at ? "Completed" : "Started"} {relativeTime(timing)}
              </time>
            )}
          </div>
        </li>
      );
    })}
  </ol>
);
