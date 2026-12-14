import { EvidenceFile } from "@monitor/components/evidence-file";
import type { OperationAttempt, PublicEvidence, SnapshotOperation } from "@monitor/lib/dashboard-types";

type EvidenceProps = {
  operation: SnapshotOperation;
  revision: string;
};

export const RepairEvidence = ({
  operation,
  revision,
  files = operation.public_evidence,
}: EvidenceProps & { files?: PublicEvidence[] }): React.JSX.Element => {
  const heading = operation.kind === "classify" ? "Classification prompts and logs" : "Repair patches and logs";

  return (
    <section className="operation-public-evidence" aria-label={heading}>
      <h3>{heading}</h3>
      {files?.map((file) => (
        <EvidenceFile
          key={`${revision}/${file.event_id}/${file.member}`}
          revision={revision}
          item={file}
          operation={operation.id}
        />
      ))}
    </section>
  );
};

// Supplemental logs carry a round prefix. The validated bundle omits it.
function validatorLabel(ref: PublicEvidence["ref"], attempt: OperationAttempt): string | undefined {
  if (ref.kind !== "log") return undefined;

  const prefix = `round-${attempt.iteration}-`;
  const name = ref.name.startsWith(prefix) ? ref.name.slice(prefix.length) : ref.name;
  const match = /^validator-(\d{2,})(?:-command-(\d{2,}))?\.log$/.exec(name);

  if (!match) return undefined;

  const validator = attempt.validations?.[Number(match[1]) - 1]?.name ?? `Validator ${Number(match[1])}`;

  return match[2] ? `${validator} · command ${Number(match[2])}` : `${validator} · summary`;
}

export function AttemptFiles({
  operation,
  revision,
  files,
  attempt,
}: EvidenceProps & { files: PublicEvidence[]; attempt: OperationAttempt }): React.JSX.Element {
  const patches = [];
  const primary = [];
  const logs = [];

  for (const file of files) {
    const validator = validatorLabel(file.ref, attempt);
    const agent = file.ref.name === `round-${attempt.iteration}-agent.log`;
    const label = agent ? "Agent log" : (validator ?? file.ref.name);
    const patch = file.ref.kind === "patch";

    const entry = (
      <EvidenceFile
        key={`${revision}/${file.event_id}/${file.member}`}
        revision={revision}
        item={file}
        operation={operation.id}
        label={patch ? "Patch" : label}
      />
    );

    if (patch) patches.push(entry);
    else if (validator) logs.push(entry);
    else primary.push(entry);
  }

  return (
    <section className="operation-public-evidence" aria-label={`Files for attempt ${attempt.iteration}`}>
      <h4>Files</h4>
      {patches}
      {primary}
      {logs.length > 0 && (
        <details className="operation-attempt__logs">
          <summary>Validator logs ({logs.length})</summary>
          {logs}
        </details>
      )}
    </section>
  );
}
