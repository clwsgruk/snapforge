import { StatusIndicator } from "@monitor/components/status-indicator";
import type { OperationAttempt } from "@monitor/lib/dashboard-types";
import { humanize } from "@monitor/views/workflows/lib/operation-presentation";
import { artifactEvidence, EvidenceList } from "@monitor/views/workflows/operation-evidence";

import { AttemptEvidence } from "./attempt-evidence";
import type { RepairRound } from "./lib/repair-rounds";

export const attemptTone = (attempt: OperationAttempt): "success" | "error" | "warning" | "information" => {
  if (attempt.status === "validated") return "success";

  if (attempt.status === "rejected" || attempt.status === "error") return "error";

  if (attempt.status === "no-patch") return "warning";

  return "information";
};

type AttemptsProps = {
  revision?: string;
  controllerRepository?: string;
};

const AttemptDetail = ({
  round,
  latest,
  revision,
  controllerRepository,
}: AttemptsProps & { round: RepairRound; latest: boolean }): React.JSX.Element => {
  const { attempt, source: operation } = round;
  const evidence = artifactEvidence(attempt.evidence ?? [], operation);

  return (
    <details className="operation-attempt" open={latest}>
      <summary>
        <span>Attempt {attempt.iteration}</span>
        <StatusIndicator tone={attemptTone(attempt)} label={humanize(attempt.status)} />
      </summary>
      <div className="operation-attempt__body">
        {attempt.failed_validator && (
          <p className="operation-attempt__validator">
            Failed validator: <strong>{attempt.failed_validator}</strong>
          </p>
        )}
        {attempt.diagnostic && <p className="operation-diagnostic">{attempt.diagnostic}</p>}
        <AttemptEvidence round={round} revision={revision} />
        {attempt.patch_digest && (
          <div className="operation-digest">
            <span>Candidate patch digest</span>
            <code>{attempt.patch_digest}</code>
          </div>
        )}
        {evidence.length > 0 && (
          <section aria-label={`Evidence for attempt ${attempt.iteration}`}>
            <h4>Evidence</h4>
            <EvidenceList controllerRepository={controllerRepository} evidence={evidence} operation={operation} />
          </section>
        )}
        {attempt.usage?.model && <small>Model: {attempt.usage.model}</small>}
        {attempt.usage && <small>Runner time: {attempt.usage.runner_seconds}s</small>}
      </div>
    </details>
  );
};

export function RepairAttempts({
  rounds,
  latest,
  revision,
  controllerRepository,
}: AttemptsProps & { rounds: RepairRound[]; latest: boolean }): React.JSX.Element | null {
  if (!rounds.length) return null;

  const heading = latest ? "Latest repair attempt" : "Previous repair attempts";

  return (
    <section className="operation-attempts" aria-label={heading}>
      <h3>{heading}</h3>
      <div className="operation-attempts__list">
        {rounds.map((round) => (
          <AttemptDetail
            key={round.attempt.iteration}
            round={round}
            latest={latest}
            revision={revision}
            controllerRepository={controllerRepository}
          />
        ))}
      </div>
    </section>
  );
}
