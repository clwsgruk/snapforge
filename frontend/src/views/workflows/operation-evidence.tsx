import { useEffect, useState } from "react";

import type { OperationEvidence, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { evidenceURL } from "@monitor/views/workflows/lib/operation-graph";
import { humanize } from "@monitor/views/workflows/lib/operation-presentation";
import { OperationLink } from "@monitor/views/workflows/operation-link";

export const artifactEvidence = (evidence: OperationEvidence[], operation: SnapshotOperation): OperationEvidence[] => {
  const hasPublishedPatch = operation.public_evidence?.some((file) => file.ref.kind === "patch");

  return evidence.filter(
    (item) => item.kind !== "repair-candidate" || item.artifact_id !== undefined || !hasPublishedPatch,
  );
};

export const EvidenceList = ({
  evidence,
  operation,
  controllerRepository,
}: {
  evidence: OperationEvidence[];
  operation: SnapshotOperation;
  controllerRepository?: string;
}): React.JSX.Element => {
  const [now, setNow] = useState(() => new Date());

  useEffect((): (() => void) | undefined => {
    const nextExpiry = evidence.reduce((next, item) => {
      const time = Date.parse(item.expires_at);

      return time > now.getTime() ? Math.min(next, time) : next;
    }, Infinity);

    if (!Number.isFinite(nextExpiry)) return undefined;

    // Browser timers accept at most a signed 32-bit delay.
    const delay = Math.min(nextExpiry - Date.now(), 2_147_483_647);
    const timer = window.setTimeout(() => setNow(new Date()), delay);

    return (): void => window.clearTimeout(timer);
  }, [evidence, now]);

  return (
    <ul className="operation-evidence-list">
      {evidence.map((item) => {
        const url = evidenceURL(item, operation, now, controllerRepository);
        const expiresAt = Date.parse(item.expires_at);
        const unavailable = item.redacted && expiresAt <= now.getTime() ? "Expired" : "Not published";

        return (
          <li key={`${item.run_id}:${item.artifact_id ?? item.name}:${item.digest}`}>
            <div className="operation-evidence-list__heading">
              <strong>{humanize(item.kind ?? item.name)}</strong>
              {url ? (
                <OperationLink url={url}>
                  Download artifact (GitHub sign-in required)
                  <span className="monitor-visually-hidden">
                    : {item.name}, run {item.run_id} attempt {item.run_attempt}
                  </span>
                </OperationLink>
              ) : (
                <span>{unavailable}</span>
              )}
            </div>
            <span>{item.name}</span>
            <code>{item.digest}</code>
            <small>
              Run {item.run_id} · attempt {item.run_attempt} · expires{" "}
              <time dateTime={item.expires_at}>{item.expires_at}</time>
              {item.redacted ? " · redacted" : ""}
            </small>
          </li>
        );
      })}
    </ul>
  );
};
