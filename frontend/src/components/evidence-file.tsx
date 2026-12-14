import "@monitor/components/evidence-file.css";
import { useState } from "react";

import { useEvidenceText } from "@monitor/hooks/use-evidence-text";
import type { PublicEvidence } from "@monitor/lib/dashboard-types";
import { evidenceURL } from "@monitor/lib/public-evidence";

import { PatchDiff } from "./patch-diff";
import { PromptReview } from "./prompt-review";

function evidenceContent(text: string, ref: PublicEvidence["ref"]): React.JSX.Element {
  if (ref.kind === "prompt") return <PromptReview text={text} />;

  if (ref.kind === "patch") return <PatchDiff label={`Diff for ${ref.name}`} text={text} />;

  return <pre tabIndex={0}>{text}</pre>;
}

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
  const [requested, setRequested] = useState(false);
  const { ref } = item;

  return (
    <details
      className="evidence-file"
      onToggle={(event) => {
        if (event.currentTarget.open) setRequested(true);
      }}
    >
      <summary title={ref.name}>
        {!label && ref.iteration > 0 && `Round ${ref.iteration} · `}
        {label ?? (ref.kind === "patch" ? "Patch" : ref.name)} <small>{ref.size.toLocaleString()} bytes</small>
      </summary>
      {requested && <EvidenceContent item={item} operation={operation} revision={revision} />}
    </details>
  );
};

export function EvidenceContent({
  item,
  operation,
  revision,
}: {
  item: PublicEvidence;
  operation: string;
  revision: string;
}): React.JSX.Element {
  const { ref } = item;
  const { data, loading, error, refresh } = useEvidenceText(evidenceURL(operation, ref.digest, revision));

  return (
    <>
      {error && (
        <p role="alert">
          The published evidence could not be loaded.{" "}
          <button type="button" onClick={refresh}>
            Retry
          </button>
        </p>
      )}
      {loading && <p role="status">Loading evidence…</p>}
      {data !== null && data !== "" && evidenceContent(data, ref)}
      {data === "" && <small>No output recorded.</small>}
    </>
  );
}
