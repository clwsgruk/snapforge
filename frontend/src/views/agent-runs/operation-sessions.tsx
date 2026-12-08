import { useCallback } from "react";

import { evidenceURL } from "@monitor/components/evidence-file";
import { ReviewCard } from "@monitor/components/review-card";
import { usePolledResource } from "@monitor/hooks/use-polled-resource";
import { humanize } from "@monitor/views/workflows/lib/operation-presentation";

import type { AgentRun } from "./agent-run";
import { readSession, type Session, usd } from "./session-record";
import { AgentUsage, SessionReview, Transcript } from "./session-review";

export function useOperationSessions(
  runs: AgentRun[],
  revision?: string,
): ReturnType<typeof usePolledResource<(Session | null)[]>> {
  const urls = revision ? runs.map((run) => evidenceURL(run.operation, run.file.ref.digest, revision)).join("\n") : "";

  const kind = runs.at(0)?.kind;

  const read = useCallback(
    async (signal: AbortSignal) => {
      const records: (Session | null)[] = [];

      if (!kind) return records;

      const pending = urls.split("\n");

      for (let start = 0; start < pending.length; start += 6) {
        signal.throwIfAborted();

        const batch = pending.slice(start, start + 6);
        const responses = await Promise.allSettled(batch.map((url) => readSession(url, signal, kind)));

        records.push(...responses.map((response) => (response.status === "fulfilled" ? response.value : null)));
      }

      return records;
    },
    [urls, kind],
  );

  return usePolledResource(urls || null, read, "Session evidence unavailable", null);
}

export function SessionCards({
  runs,
  revision,
  sessions,
  retry,
}: {
  runs: AgentRun[];
  revision: string;
  sessions: (Session | null)[] | null;
  retry: () => void;
}): React.JSX.Element {
  if (!sessions) return <p role="status">Loading sessions…</p>;

  return (
    <>
      <AgentUsage sessions={sessions.flatMap((session) => (session ? [session] : []))} total={runs.length} />
      <section>
        <h3>Recorded sessions</h3>
        {runs.map((run, index) => {
          const session = sessions[index];

          return (
            <ReviewCard
              key={run.id}
              title={run.title}
              context={[run.job, session && humanize(session.status)].filter(Boolean).join(" · ")}
              meta={session?.cost_usd == null ? "Cost not reported" : usd(session.cost_usd)}
            >
              {session ? (
                <>
                  <SessionReview run={run} revision={revision} session={session} />
                  <details>
                    <summary>Session transcript</summary>
                    <Transcript session={session} />
                  </details>
                </>
              ) : (
                <p role="alert">
                  Session unavailable.{" "}
                  <button type="button" onClick={retry}>
                    Retry
                  </button>
                </p>
              )}
            </ReviewCard>
          );
        })}
      </section>
    </>
  );
}
