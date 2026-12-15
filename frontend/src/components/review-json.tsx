import "./review-json.css";
import { useState, type ReactNode } from "react";

import { isJsonObject, type JsonObject, type JsonValue } from "@monitor/lib/json";

export function parseObject(text: string): JsonObject | undefined {
  try {
    const value: JsonValue = JSON.parse(text);

    return isJsonObject(value) ? value : undefined;
  } catch {
    return undefined;
  }
}

const syntax = /("(?:[^"\\]|\\.)*":?)|(-?\b\d+(?:\.\d+)?(?:[eE][+-]?\d+)?\b|\btrue\b|\bfalse\b|\bnull\b)/gu;

function colored(line: string): ReactNode[] {
  const parts = [];
  let end = 0;

  for (const match of line.matchAll(syntax)) {
    parts.push(line.slice(end, match.index));

    const token = match[0];
    const stringType = token.endsWith(":") ? "key" : "string";
    const type = match[2] ? "literal" : stringType;

    parts.push(
      <span className={`json-${type}`} key={match.index}>
        {token}
      </span>,
    );
    end = match.index + token.length;
  }

  parts.push(line.slice(end));

  return parts;
}

export const taskFocus = ["context", "guidance", "feedback"];
export const answerFocus = ["summary", "evidence", "disposition", "confidence", "verification", "commits"];

function formatLines(value: JsonObject, marked: string[]): ReactNode[] {
  const lines = JSON.stringify(value, null, 2).split("\n");
  const nodes: ReactNode[] = [];
  let active = false;

  for (const [index, line] of lines.entries()) {
    if (line.startsWith('  "')) active = marked.some((key) => line.startsWith(`  ${JSON.stringify(key)}:`));

    nodes.push(
      <span key={index} className={active && line !== "}" ? "json-line json-line--focus" : "json-line"}>
        <i aria-hidden="true" data-line={index + 1} />
        <span>
          {colored(line)}
          {index < lines.length - 1 && "\n"}
        </span>
      </span>,
    );
  }

  return nodes;
}

export function ReviewJSON({
  value,
  focus = [],
  original,
  label,
}: {
  value: JsonObject;
  focus?: string[];
  original?: string;
  label: string;
}): React.JSX.Element {
  const [raw, setRaw] = useState(false);
  const marked = focus.filter((key) => Object.hasOwn(value, key));
  const formatted = formatLines(value, marked);

  return (
    <div className="review-json">
      <strong className="review-json__label">{label}</strong>
      {marked.length > 0 && !raw && (
        <p className="review-json__focus">
          <strong>Review focus</strong> <code>{marked.join(", ")}</code>
        </p>
      )}
      {raw ? (
        <pre tabIndex={0}>{original}</pre>
      ) : (
        <pre tabIndex={0} aria-label={label}>
          <code>{formatted}</code>
        </pre>
      )}
      {original !== undefined && (
        <button className="review-json__original" type="button" aria-pressed={raw} onClick={() => setRaw(!raw)}>
          Original JSON
        </button>
      )}
    </div>
  );
}
