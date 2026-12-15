import { useCallback, useMemo } from "react";

import { ReviewCard } from "@monitor/components/review-card";
import { usePolledResource } from "@monitor/hooks/use-polled-resource";
import { evidenceURL } from "@monitor/lib/public-evidence";
import { humanize } from "@monitor/views/workflows/lib/operation-presentation";

import type { AgentRun } from "./agent-run";
import { readSession, type Session, usd } from "./session-record";
import { AgentUsage, SessionReview } from "./session-review";
import { SessionTranscript } from "./session-transcript";

export function useOperationSessions(
  runs: AgentRun[],
  revision?: string,
): ReturnType<typeof usePolledResource<(Session | null)[]>> {
  const urls = useMemo(
    () => (revision ? runs.map((run) => evidenceURL(run.operation, run.file.ref.digest, revision)) : []),
    [runs, revision],
  );

  const kind = runs.at(0)?.kind;
  const key = urls.length ? JSON.stringify([kind, ...urls]) : null;

  // Content is immutable within this revision. Keep successful reads across
  // retries, but count each invocation independently even if digests match.
  const cache = useMemo(() => ({ key, loaded: new Map<string, Session>() }), [key]);

  const read = useCallback(
    async (signal: AbortSignal) => {
      if (!kind) return [];

      const pending = [...new Set(urls)].filter((url) => !cache.loaded.has(url));

      for (let start = 0; start < pending.length; start += 6) {
        signal.throwIfAborted();

        const batch = pending.slice(start, start + 6);
        const responses = await Promise.allSettled(batch.map((url) => readSession(url, signal, kind)));

        signal.throwIfAborted();
        responses.forEach((response, index) => {
          if (response.status === "fulfilled") cache.loaded.set(batch[index], response.value);
        });
      }

      return urls.map((url) => cache.loaded.get(url) ?? null);
    },
    [urls, kind, cache],
  );

  return usePolledResource(cache.key, read, "Session evidence unavailable", null);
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
                    <SessionTranscript session={session} />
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
