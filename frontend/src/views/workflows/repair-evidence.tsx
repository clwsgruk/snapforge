import { EvidenceFile } from "@monitor/components/evidence-file";
import type { SnapshotOperation } from "@monitor/lib/dashboard-types";

export const RepairEvidence = ({
  operation,
  revision,
}: {
  operation: SnapshotOperation;
  revision: string;
}): React.JSX.Element => {
  const heading = operation.kind === "classify" ? "Classification prompts and logs" : "Repair patches and logs";

  return (
    <section className="operation-public-evidence" aria-label={heading}>
      <h3>{heading}</h3>
      {operation.public_evidence?.map((file) => (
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
