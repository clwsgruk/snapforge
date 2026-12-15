import { useLayoutEffect, useRef } from "react";

import { AppLink, followDetail, returnToDetail, useLocation } from "@monitor/app/router";
import type { AgentRun } from "@monitor/components/session/agent-run";
import type { Session } from "@monitor/components/session/session-record";
import { SessionTranscript } from "@monitor/components/session/session-transcript";

export function transcriptURL(path: string, run: string | null): string {
  const url = new URL(path, window.location.href);

  if (run) url.searchParams.set("transcript", run);
  else url.searchParams.delete("transcript");

  return url.pathname + url.search;
}

export function TranscriptLink({ run, multiple }: { run: AgentRun; multiple: boolean }): React.JSX.Element {
  const { pathname, search } = useLocation();
  const current = new URLSearchParams(search).get("transcript") === run.id;
  const wasOpen = useRef(false);
  const target = useRef<HTMLSpanElement>(null);

  useLayoutEffect(() => {
    const link = target.current?.querySelector("a");

    const returning = wasOpen.current && !current;

    wasOpen.current = current;

    if (!returning || !link) return undefined;

    // Let the browser restore history before positioning the original attempt.
    const frame = requestAnimationFrame(() => {
      if (link.closest("[hidden]")) return;

      const attempt = link.closest("details");

      if (attempt) attempt.open = true;

      link.focus({ preventScroll: true });
      link.scrollIntoView({ block: "center" });
    });

    return (): void => cancelAnimationFrame(frame);
  }, [current]);

  return (
    <span ref={target}>
      <AppLink className="app-link" href={transcriptURL(pathname + search, run.id)} followHref={followDetail}>
        View full transcript{multiple && ` · ${run.context}`}
      </AppLink>
    </span>
  );
}

export function RepairTranscript({
  run,
  session,
  back,
  retry,
}: {
  run: AgentRun;
  session?: Session | null;
  back: string;
  retry: () => void;
}): React.JSX.Element {
  const heading = useRef<HTMLHeadingElement>(null);

  useLayoutEffect(() => {
    heading.current?.focus({ preventScroll: true });
    heading.current?.scrollIntoView({ block: "start" });
  }, []);

  return (
    <section className="repair-transcript">
      <div className="attempt-files__heading">
        <h4 ref={heading} tabIndex={-1}>
          {run.context} · Transcript
        </h4>
        <AppLink className="app-link" href={back} followHref={returnToDetail}>
          Back to attempt {run.file.ref.iteration}
        </AppLink>
      </div>
      {session === undefined && <p role="status">Loading session…</p>}
      {session === null && (
        <p role="alert">
          Session unavailable.{" "}
          <button type="button" onClick={retry}>
            Retry
          </button>
        </p>
      )}
      {session && <SessionTranscript session={session} />}
    </section>
  );
}
