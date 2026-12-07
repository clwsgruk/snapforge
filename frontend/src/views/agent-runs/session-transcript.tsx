import { isJsonObject, isString, type JsonObject, type JsonValue } from "@monitor/lib/json";

type Entry = { role: "Assistant" | "Tool" | "Session"; text: string; count: number };

function entries(text: string, indented: boolean): Entry[] {
  const turns: Entry[] = [];

  for (const line of text.split("\n")) {
    const previous = turns.at(-1);

    if (indented && previous?.role === "Assistant" && line.startsWith("\t")) {
      previous.text += `\n${line.slice(1)}`;
    } else if (line.startsWith("Tool: ")) {
      const activity = line.slice(6);

      if (previous?.role === "Tool" && previous.text === activity) previous.count += 1;
      else turns.push({ role: "Tool", text: activity, count: 1 });
    } else if (line.startsWith("Assistant: ")) {
      turns.push({ role: "Assistant", text: line.slice(11), count: 1 });
    } else if (!previous || line.startsWith("Retry after ") || line === "[remaining events unavailable]") {
      turns.push({ role: "Session", text: line, count: 1 });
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

export function SessionTranscript({ text, indented }: { text: string; indented: boolean }): React.JSX.Element {
  return (
    <ol className="session-transcript" aria-label="Session events" tabIndex={0}>
      {entries(text, indented).map((entry, index) => (
        <li key={index}>
          <strong className="session-role">{entry.role}</strong>
          {entry.role === "Assistant" ? <AssistantMessage text={entry.text} /> : <span>{entry.text}</span>}
          {entry.count > 1 && <small> × {entry.count}</small>}
        </li>
      ))}
    </ol>
  );
}
