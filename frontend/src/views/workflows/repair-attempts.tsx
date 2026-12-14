import { StatusIndicator } from "@monitor/components/status-indicator";
import type {
  OperationAttempt,
  OperationValidation,
  PublicEvidence,
  SnapshotOperation,
} from "@monitor/lib/dashboard-types";
import { humanize } from "@monitor/views/workflows/lib/operation-presentation";
import { artifactEvidence, EvidenceList } from "@monitor/views/workflows/operation-evidence";

import { AttemptFiles } from "./repair-evidence";

const attemptTone = (attempt: OperationAttempt): "success" | "error" | "warning" | "information" => {
  if (attempt.status === "validated") return "success";

  if (attempt.status === "rejected" || attempt.status === "error") return "error";

  if (attempt.status === "no-patch") return "warning";

  return "information";
};

const validationTone = (status: OperationValidation["status"]): "success" | "error" | "information" => {
  if (status === "passed") return "success";

  if (status === "failed") return "error";

  return "information";
};

const AttemptDetail = ({
  attempt,
  operation,
  latest,
  files,
  revision,
  controllerRepository,
}: {
  attempt: OperationAttempt;
  operation: SnapshotOperation;
  latest: boolean;
  files: PublicEvidence[];
  revision?: string;
  controllerRepository?: string;
}): React.JSX.Element => {
  const evidence = artifactEvidence(attempt.evidence ?? [], operation);

  return (
    <details className="operation-attempt" open={latest}>
      <summary>
        <span>
          Attempt {attempt.iteration}
          {latest ? " · latest" : ""}
        </span>
        <StatusIndicator tone={attemptTone(attempt)} label={humanize(attempt.status)} />
      </summary>
      <div className="operation-attempt__body">
        {attempt.failed_validator && (
          <p className="operation-attempt__validator">
            Failed validator: <strong>{attempt.failed_validator}</strong>
          </p>
        )}
        {attempt.diagnostic && <p className="operation-diagnostic">{attempt.diagnostic}</p>}
        {revision && files.length > 0 && (
          <AttemptFiles operation={operation} revision={revision} files={files} attempt={attempt} />
        )}
        {attempt.patch_digest && (
          <div className="operation-digest">
            <span>Candidate patch digest</span>
            <code>{attempt.patch_digest}</code>
          </div>
        )}
        {(attempt.validations?.length ?? 0) > 0 && (
          <section aria-label={`Validators for attempt ${attempt.iteration}`}>
            <h4>Validators</h4>
            <ul className="operation-validator-list">
              {attempt.validations?.map((validation) => (
                <li key={validation.name}>
                  <span>{validation.name}</span>
                  <StatusIndicator tone={validationTone(validation.status)} label={humanize(validation.status)} />
                </li>
              ))}
            </ul>
          </section>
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

export const RepairAttempts = ({
  operation,
  files,
  revision,
  controllerRepository,
}: {
  operation: SnapshotOperation;
  files: PublicEvidence[];
  revision?: string;
  controllerRepository?: string;
}): React.JSX.Element | null => {
  const attempts = [...(operation.attempts ?? [])];

  attempts.sort((left, right) => left.iteration - right.iteration);

  if (attempts.length === 0) return null;

  return (
    <section className="operation-attempts" aria-labelledby="operation-attempts-heading">
      <div className="operation-section-heading">
        <h3 id="operation-attempts-heading">Repair attempts</h3>
        {operation.budget && (
          <span>
            {operation.budget.used_iterations} of {operation.budget.max_iterations} used
          </span>
        )}
      </div>
      <div className="operation-attempts__list">
        {attempts.map((attempt, index) => (
          <AttemptDetail
            attempt={attempt}
            controllerRepository={controllerRepository}
            key={attempt.iteration}
            files={files.filter((file) => file.ref.iteration === attempt.iteration)}
            revision={revision}
            latest={index === attempts.length - 1}
            operation={operation}
          />
        ))}
      </div>
    </section>
  );
};
