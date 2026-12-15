import { useCallback } from "react";

import { useLocation } from "@monitor/app/router";
import { DetailSections } from "@monitor/components/detail-sections";
import { WorkflowRuns } from "@monitor/components/operation/operation-phases";
import { OwningOperation } from "@monitor/components/operation/owning-operation";
import type { AgentRun } from "@monitor/components/session/agent-run";
import { readSession, type Session } from "@monitor/components/session/session-record";
import { SessionReview } from "@monitor/components/session/session-review";
import { SessionTranscript } from "@monitor/components/session/session-transcript";
import { usePolledResource } from "@monitor/hooks/use-polled-resource";
import type { SnapshotOperation } from "@monitor/lib/dashboard-types";
import { evidenceURL } from "@monitor/lib/public-evidence";

export function useAgentSession(run?: AgentRun, revision?: string): ReturnType<typeof usePolledResource<Session>> {
  const url = run && revision ? evidenceURL(run.operation, run.file.ref.digest, revision) : null;
  const kind = run?.kind;

  const read = useCallback(
    (signal: AbortSignal) => {
      if (!url || !kind) throw new Error("Session unavailable");

      return readSession(url, signal, kind);
    },
    [url, kind],
  );

  return usePolledResource(url, read, "Session unavailable", null);
}

export function AgentSessionDetail({
  run,
  operation,
  operationHref,
  revision,
  record,
}: {
  run: AgentRun;
  operation?: SnapshotOperation;
  operationHref: string;
  revision: string;
  record: ReturnType<typeof useAgentSession>;
}): React.JSX.Element {
  const { data: session, error, refresh } = record;
  const { search } = useLocation();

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
      initial={new URLSearchParams(search).get("tab") === "transcript" ? "Transcript" : undefined}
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
        { label: "Transcript", content: <SessionTranscript session={session} /> },
        { label: "GitHub Actions", content: operation && <WorkflowRuns operation={operation} /> },
      ]}
    />
  );
}
