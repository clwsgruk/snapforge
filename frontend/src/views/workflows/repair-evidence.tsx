import { useState } from "react";

import type { PublicEvidence, SnapshotOperation } from "@monitor/lib/dashboard-types";

const EvidenceFile = ({ item, operation }: { item: PublicEvidence; operation: string }): React.JSX.Element => {
  const [content, setContent] = useState<string>();
  const [status, setStatus] = useState<"idle" | "loading" | "failed">("idle");
  const { ref } = item;

  const read = async (): Promise<void> => {
    if (content !== undefined || status === "loading") return;

    setStatus("loading");

    try {
      const response = await fetch(
        `/api/v1/evidence/${encodeURIComponent(operation)}/${encodeURIComponent(ref.digest)}`,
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
        Round {ref.iteration} · {ref.kind === "patch" ? "Patch" : ref.name} ({ref.size.toLocaleString()} bytes)
      </summary>
      {status === "failed" && (
        <p role="status">The published evidence could not be loaded. Close and reopen to retry.</p>
      )}
      {status === "loading" && <p role="status">Loading evidence…</p>}
      {content !== undefined && <pre tabIndex={0}>{content}</pre>}
    </details>
  );
};

export const RepairEvidence = ({ operation }: { operation: SnapshotOperation }): React.JSX.Element => (
  <section className="operation-public-evidence" aria-label="Repair patches and logs">
    <h3>Repair patches and logs</h3>
    {operation.public_evidence?.map((file) => (
      <EvidenceFile key={`${file.event_id}/${file.member}`} item={file} operation={operation.id} />
    ))}
  </section>
);
