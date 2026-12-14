import { EvidenceFile } from "@monitor/components/evidence-file";
import type { PublicEvidence, SnapshotOperation } from "@monitor/lib/dashboard-types";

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
