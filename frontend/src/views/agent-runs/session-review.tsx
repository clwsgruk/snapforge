import { useCallback, useState } from "react";

import { evidenceURL } from "@monitor/components/evidence-file";
import { PromptReview } from "@monitor/components/prompt-review";
import { ReviewJSON, answerFocus, parseObject } from "@monitor/components/review-json";
import { usePolledResource } from "@monitor/hooks/use-polled-resource";
import { isString } from "@monitor/lib/json";

import type { AgentRun } from "./agent-run";
import { type Session, usd } from "./session-record";
import { SessionTranscript } from "./session-transcript";
import "./agent-runs.css";

export function AgentUsage({
  sessions,
  total,
  single = false,
}: {
  sessions: Session[];
  total: number;
  single?: boolean;
}): React.JSX.Element {
  const models = new Set<string>(),
    providers = new Set<string>();

  for (const s of sessions) {
    const split = s.model.indexOf("/");

    models.add(split < 0 ? s.model : s.model.slice(split + 1));

    const provider = split < 0 ? "Not reported" : s.model.slice(0, split);

    providers.add(provider === "openrouter" ? "OpenRouter" : provider);
  }

  const known = sessions.flatMap((s) => (s.cost_usd === null ? [] : [s.cost_usd]));
  const cost = known.reduce((a, b) => a + b, 0);
  const totalLabel = known.length === total ? "Total cost (USD)" : "Reported cost (USD)";
  const label = single ? "Session cost (USD)" : totalLabel;

  return (
    <section aria-label="Agent usage" className="agent-usage">
      <div className="agent-usage__heading">
        <h3>Agent usage</h3>
        <small>{single ? "This session" : `${total} ${total === 1 ? "session" : "sessions"}`}</small>
      </div>
      <dl className="agent-metrics">
        <div>
          <dt>{label}</dt>
          <dd>{known.length ? usd(cost) : "Not reported"}</dd>
        </div>
        <div>
          <dt>Model</dt>
          <dd>{[...models].join(", ") || "Not reported"}</dd>
        </div>
        <div>
          <dt>Provider</dt>
          <dd>{[...providers].join(", ") || "Not reported"}</dd>
        </div>
      </dl>
      {!single && known.length < total && (
        <small>
          Cost reported for {known.length} of {total} sessions.
        </small>
      )}
    </section>
  );
}

function usePrompt(url?: string): ReturnType<typeof usePolledResource<string>> {
  const read = useCallback(
    async (signal: AbortSignal) => {
      if (!url) throw new Error("Prompt unavailable");

      const response = await fetch(url, { signal });

      if (!response.ok) throw new Error("Prompt unavailable");

      return response.text();
    },
    [url],
  );

  return usePolledResource(url ?? null, read, "Prompt unavailable", null);
}

export function SessionReview({
  run,
  revision,
  session,
}: {
  run: AgentRun;
  revision: string;
  session: Session;
}): React.JSX.Element {
  const [display, setDisplay] = useState<"answer" | "task" | "schema">("answer");
  const [requested, setRequested] = useState(false);
  const url = run.prompt && evidenceURL(run.operation, run.prompt.ref.digest, revision);

  const prompt = usePrompt(requested ? url : undefined);
  const answer = session.validated_for ? session.answer : parseObject(session.result);
  const [firstLine, ...remaining] = session.result.split("\n");
  const legacyDetail = remaining.join("\n").trimStart();

  const legacySummary = !answer && (legacyDetail || display !== "answer") ? firstLine : "";
  const summary = isString(answer?.summary) ? answer.summary : legacySummary;
  const schema = session.validated_for === "classify" ? "classification" : "repair";

  const showPrompt = (mode: "task" | "schema"): void => {
    setRequested(true);
    setDisplay(mode);
  };

  return (
    <>
      {summary && <p className="session-lead">{summary}</p>}
      <AgentUsage sessions={[session]} total={1} single />
      <section className="agent-run-result">
        <h3>Review evidence</h3>
        <div className="session-evidence">
          <div className="review-switch">
            {url && (
              <div role="group" aria-label="Evidence display">
                <button type="button" aria-pressed={display === "answer"} onClick={() => setDisplay("answer")}>
                  {answer ? "Returned JSON" : "Result"}
                </button>
                <button type="button" aria-pressed={display !== "answer"} onClick={() => showPrompt("task")}>
                  Task JSON
                </button>
              </div>
            )}
            {session.validated_for &&
              (url ? (
                <button type="button" className="schema-link" onClick={() => showPrompt("schema")}>
                  Matches {schema} schema
                </button>
              ) : (
                <small>Matches {schema} schema</small>
              ))}
          </div>
          <div hidden={display !== "answer"}>
            {answer ? (
              <ReviewJSON value={answer} label="Returned JSON" focus={answerFocus} />
            ) : (
              <p className="session-message">{legacyDetail || session.result}</p>
            )}
            {session.validated_for && !answer && <small>The full answer was withheld from public evidence.</small>}
          </div>
          {requested && (
            <div hidden={display === "answer"}>
              {prompt.data !== null && <PromptReview text={prompt.data} showSchema={display === "schema"} />}
              {prompt.loading && <p role="status">Loading prompt…</p>}
              {prompt.error && (
                <p role="alert">
                  Prompt unavailable.{" "}
                  <button type="button" onClick={prompt.refresh}>
                    Retry
                  </button>
                </p>
              )}
            </div>
          )}
        </div>
      </section>
    </>
  );
}

export function Transcript({ session }: { session: Session }): React.JSX.Element {
  return <SessionTranscript text={session.transcript} indented={session.transcript_format === "indented-v1"} />;
}
