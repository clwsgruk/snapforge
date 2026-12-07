import { isJsonObject, isString, type JsonObject, type JsonValue } from "@monitor/lib/json";

type Entry = { role: "Assistant" | "Tool" | "Session"; text: string; calls?: string[] };

function entries(text: string, indented: boolean): Entry[] {
  const turns: Entry[] = [];

  for (const line of text.split("\n")) {
    const previous = turns.at(-1);

    if (indented && previous?.role === "Assistant" && line.startsWith("\t")) {
      previous.text += `\n${line.slice(1)}`;
    } else if (indented && previous?.calls && line.startsWith("\t")) {
      previous.calls[previous.calls.length - 1] = line.slice(1);
    } else if (line.startsWith("Tool: ")) {
      const activity = line.slice(6);

      if (previous?.calls && previous.text === activity) previous.calls.push("");
      else turns.push({ role: "Tool", text: activity, calls: [""] });
    } else if (line.startsWith("Assistant: ")) {
      turns.push({ role: "Assistant", text: line.slice(11) });
    } else if (
      !previous ||
      line.startsWith("Retry after ") ||
      ["[remaining events unavailable]", "[truncated]"].includes(line)
    ) {
      turns.push({ role: "Session", text: line });
    } else {
      previous.text += `\n${line}`;
    }
  }

  return turns;
}

const answerObject = (text: string): JsonObject | undefined => {
  if (!text.trimStart().startsWith("{")) return undefined;

  try {
    const value: JsonValue = JSON.parse(text);

    return isJsonObject(value) ? value : undefined;
  } catch {
    return undefined;
  }
};

const answerValue = (value: JsonValue | undefined): string => {
  if (isString(value)) return value;

  if (Array.isArray(value) && value.every(isString)) return value.map((item) => `• ${item}`).join("\n");

  return JSON.stringify(value, null, 2);
};

function AssistantMessage({ text }: { text: string }): React.JSX.Element {
  const answer = answerObject(text);

  if (!answer || !Object.keys(answer).length) return <div className="session-message">{text}</div>;

  return (
    <dl className="session-answer">
      {Object.entries(answer).map(([name, value]) => (
        <div key={name}>
          <dt>{name.replaceAll("_", " ")}</dt>
          <dd className="session-message">{answerValue(value)}</dd>
        </div>
      ))}
    </dl>
  );
}

function ToolCalls({ activity, calls }: { activity: string; calls: string[] }): React.JSX.Element {
  const label = (
    <>
      {activity}
      {calls.length > 1 && <small> × {calls.length}</small>}
    </>
  );

  if (!calls.some(Boolean)) return <span>{label}</span>;

  return (
    <details className="session-tool">
      <summary>{label}</summary>
      <ol aria-label="Tool call details">
        {calls.map((detail, index) => (
          <li key={index}>
            <code>{detail || "Details unavailable"}</code>
          </li>
        ))}
      </ol>
    </details>
  );
}

function EntryBody({ entry }: { entry: Entry }): React.JSX.Element {
  if (entry.calls) return <ToolCalls activity={entry.text} calls={entry.calls} />;

  if (entry.role === "Assistant") return <AssistantMessage text={entry.text} />;

  return <span>{entry.text}</span>;
}

export function SessionTranscript({ text, indented }: { text: string; indented: boolean }): React.JSX.Element {
  return (
    <ol className="session-transcript" aria-label="Session events" tabIndex={0}>
      {entries(text, indented).map((entry, index) => (
        <li key={index}>
          <strong className="session-role">{entry.role}</strong>
          <EntryBody entry={entry} />
        </li>
      ))}
    </ol>
  );
}
