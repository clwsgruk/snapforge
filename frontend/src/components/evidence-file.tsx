import "@monitor/components/evidence-file.css";
import { useState } from "react";

import { withRevision } from "@monitor/app/revision-url";
import type { PublicEvidence } from "@monitor/lib/dashboard-types";

import { PromptReview } from "./prompt-review";

export const evidenceURL = (operation: string, digest: string, revision: string): string =>
  withRevision(`/api/v1/evidence/${encodeURIComponent(operation)}/${encodeURIComponent(digest)}`, revision);

export const EvidenceFile = ({
  item,
  operation,
  revision,
  label,
}: {
  item: PublicEvidence;
  operation: string;
  revision: string;
  label?: string;
}): React.JSX.Element => {
  const [content, setContent] = useState<string>();
  const [status, setStatus] = useState<"idle" | "loading" | "failed">("idle");
  const { ref } = item;

  const read = async (): Promise<void> => {
    if (content !== undefined || status === "loading") return;

    setStatus("loading");

    try {
      const response = await fetch(evidenceURL(operation, ref.digest, revision));

      if (!response.ok) throw new Error("Evidence unavailable");

      setContent(await response.text());
      setStatus("idle");
    } catch {
      setStatus("failed");
    }
  };

  return (
    <details
      className="evidence-file"
      onToggle={(event) => {
        if (event.currentTarget.open) void read();
      }}
    >
      <summary>
        {!label && ref.iteration > 0 && `Round ${ref.iteration} · `}
        {label ?? (ref.kind === "patch" ? "Patch" : ref.name)} ({ref.size.toLocaleString()} bytes)
      </summary>
      {status === "failed" && (
        <p role="status">The published evidence could not be loaded. Close and reopen to retry.</p>
      )}
      {status === "loading" && <p role="status">Loading evidence…</p>}
      {content !== undefined &&
        (ref.kind === "prompt" ? <PromptReview text={content} /> : <pre tabIndex={0}>{content}</pre>)}
    </details>
  );
};
