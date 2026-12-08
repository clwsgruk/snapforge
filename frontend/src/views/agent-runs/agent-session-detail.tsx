import { useCallback } from "react";

import { DetailSections } from "@monitor/components/detail-sections";
import { evidenceURL } from "@monitor/components/evidence-file";
import { usePolledResource } from "@monitor/hooks/use-polled-resource";
import type { SnapshotOperation } from "@monitor/lib/dashboard-types";
import { WorkflowRuns } from "@monitor/views/workflows/operation-phases";
import { OwningOperation } from "@monitor/views/workflows/owning-operation";

import type { AgentRun } from "./agent-run";
import { readSession } from "./session-record";
import { SessionReview, Transcript } from "./session-review";

export function AgentSessionDetail({
  run,
  operation,
  operationHref,
  revision,
}: {
  run: AgentRun;
  operation?: SnapshotOperation;
  operationHref: string;
  revision: string;
}): React.JSX.Element {
  const url = evidenceURL(run.operation, run.file.ref.digest, revision);
  const read = useCallback((signal: AbortSignal) => readSession(url, signal, run.kind), [url, run.kind]);
  const { data: session, error, refresh } = usePolledResource(url, read, "Session unavailable", null);

  if (error)
    return (
      <p role="alert">
        The session could not be loaded.{" "}
        <button type="button" onClick={refresh}>
          Retry
        </button>
      </p>
    );

  if (!session) return <p role="status">Loading session…</p>;

  const owner = operation && <OwningOperation operation={operation} href={operationHref} />;

  return (
    <DetailSections
      sections={[
        {
          label: "Review",
          content: (
            <>
              <SessionReview run={run} revision={revision} session={session} />
              {owner}
            </>
          ),
        },
        { label: "Transcript", content: <Transcript session={session} /> },
        { label: "GitHub Actions", content: operation && <WorkflowRuns operation={operation} /> },
      ]}
    />
  );
}
