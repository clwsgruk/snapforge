import { useState } from "react";

import { withRevision } from "@monitor/app/revision-url";
import type { PublicEvidence, SnapshotOperation } from "@monitor/lib/dashboard-types";

const EvidenceFile = ({
  item,
  operation,
  revision,
}: {
  item: PublicEvidence;
  operation: string;
  revision: string;
}): React.JSX.Element => {
  const [content, setContent] = useState<string>();
  const [status, setStatus] = useState<"idle" | "loading" | "failed">("idle");
  const { ref } = item;

  const read = async (): Promise<void> => {
    if (content !== undefined || status === "loading") return;

    setStatus("loading");

    try {
      const response = await fetch(
        withRevision(`/api/v1/evidence/${encodeURIComponent(operation)}/${encodeURIComponent(ref.digest)}`, revision),
      );

      if (!response.ok) throw new Error("Evidence unavailable");

      setContent(await response.text());
      setStatus("idle");
    } catch {
      setStatus("failed");
    }
  };

  return (
    <details
      onToggle={(event) => {
        if (event.currentTarget.open) void read();
      }}
    >
      <summary>
        {ref.iteration > 0 && `Round ${ref.iteration} · `}
        {ref.kind === "patch" ? "Patch" : ref.name} ({ref.size.toLocaleString()} bytes)
      </summary>
      {status === "failed" && (
        <p role="status">The published evidence could not be loaded. Close and reopen to retry.</p>
      )}
      {status === "loading" && <p role="status">Loading evidence…</p>}
      {content !== undefined && <pre tabIndex={0}>{content}</pre>}
    </details>
  );
};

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
