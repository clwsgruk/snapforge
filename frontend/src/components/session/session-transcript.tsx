import "./session-transcript.css";
import { useState } from "react";

import { ReviewJSON, answerFocus, parseObject } from "@monitor/components/review-json";
import { isJsonObject, isString, type JsonValue } from "@monitor/lib/json";

import type { Session } from "./session-record";
import { transcriptEntries } from "./transcript-entries";
import { TranscriptTool } from "./transcript-tool";

const answerValue = (value: JsonValue | undefined): string => {
  if (isString(value)) return value;

  if (Array.isArray(value) && value.every(isString)) return value.map((item) => `• ${item}`).join("\n");

  return JSON.stringify(value, null, 2);
};

function sameValue(actual: JsonValue | undefined, expected: JsonValue | undefined): boolean {
  if (actual === expected) return true;

  if (Array.isArray(expected))
    return (
      Array.isArray(actual) &&
      actual.length === expected.length &&
      expected.every((item, i) => sameValue(actual[i], item))
    );

  if (!isJsonObject(actual) || !isJsonObject(expected)) return false;

  const keys = Object.keys(expected);

  return (
    keys.length === Object.keys(actual).length &&
    keys.every((key) => Object.hasOwn(actual, key) && sameValue(actual[key], expected[key]))
  );
}

function AssistantMessage({ text }: { text: string }): React.JSX.Element {
  const answer = parseObject(text);

  if (!answer || !Object.keys(answer).length) return <div className="session-message">{text}</div>;

  return (
    <>
      <dl className="session-answer">
        {Object.entries(answer).map(([name, value]) => (
          <div key={name}>
            <dt>{name.replaceAll("_", " ")}</dt>
            <dd className="session-message">{answerValue(value)}</dd>
          </div>
        ))}
      </dl>
      <details>
        <summary>Formatted JSON</summary>
        <ReviewJSON value={answer} focus={answerFocus} original={text} label="Assistant message" />
      </details>
    </>
  );
}

export function SessionTranscript({
  session,
}: {
  session: Pick<Session, "transcript" | "transcript_format" | "patches" | "answer" | "result" | "status">;
}): React.JSX.Element {
  const [messagesOnly, setMessagesOnly] = useState(false);

  const entries = transcriptEntries(
    session.transcript,
    session.transcript_format === "indented-v1",
    session.patches ?? [],
  );

  const messages = entries.filter((entry) => entry.role === "Assistant").length;
  const calls = entries.reduce((count, entry) => count + (entry.role === "Tool" ? entry.calls.length : 0), 0);

  const last = entries.at(-1);
  const lastText = last?.role === "Assistant" ? last.text.trim() : "";
  const terminal = parseObject(lastText);
  const result = session.answer ?? parseObject(session.result);
  const available = session.answer || (session.result && ["completed", "no-change"].includes(session.status));
  const matches = result ? sameValue(terminal, result) : lastText === session.result.trim();
  const showResult = available && !matches;

  return (
    <section className="transcript-view" aria-label="Session transcript">
      <div className="transcript-toolbar">
        <p className="transcript-overview">
          {messages} assistant {messages === 1 ? "message" : "messages"} · {calls} tool {calls === 1 ? "call" : "calls"}
        </p>
        {messages > 0 && calls > 0 && (
          <label>
            <input type="checkbox" checked={messagesOnly} onChange={(event) => setMessagesOnly(event.target.checked)} />{" "}
            Messages only
          </label>
        )}
      </div>
      {messages === 0 && <p className="transcript-notice">No assistant message was recorded in this transcript.</p>}
      <ol className="session-transcript" aria-label="Session events">
        {entries.map((entry, index) => (
          <li
            key={index}
            hidden={messagesOnly && messages > 0 && entry.role !== "Assistant"}
            className={`transcript-turn transcript-turn--${entry.role.toLowerCase()}`}
          >
            {entry.role === "Tool" ? (
              <TranscriptTool activity={entry.text} calls={entry.calls} />
            ) : (
              <>
                <strong className="session-role">{entry.role}</strong>
                {entry.role === "Assistant" ? <AssistantMessage text={entry.text} /> : <p>{entry.text}</p>}
              </>
            )}
          </li>
        ))}
      </ol>
      {showResult && (
        <section className="transcript-result">
          <strong className="session-role">Recorded result</strong>
          <AssistantMessage text={session.answer ? JSON.stringify(session.answer) : session.result} />
        </section>
      )}
    </section>
  );
}
