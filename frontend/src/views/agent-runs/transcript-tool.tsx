import { parseObject } from "@monitor/components/review-json";
import { isNumber, isString } from "@monitor/lib/json";

import type { SessionPatch } from "./session-record";
import type { ToolCall } from "./transcript-entries";

const toolNames = new Map(
  Object.entries({
    shell: "Shell",
    bash: "Bash",
    edit: "Edit file",
    write: "Write file",
    read: "Read file",
    patch: "Apply patch",
    apply_patch: "Apply patch",
    glob: "Find files",
    grep: "Search files",
    webfetch: "Fetch URL",
    websearch: "Web search",
    task: "Task",
    subagent: "Subagent",
    todowrite: "Update tasks",
  }),
);

const diffTone = new Map([
  ["+", "diff-add"],
  ["-", "diff-remove"],
  ["@", "diff-hunk"],
]);

function FileDiff({ patch }: { patch: SessionPatch }): React.JSX.Element {
  const lines = patch.diff.replace(/\n$/, "").split("\n");

  return (
    <details className="transcript-diff">
      <summary>
        View diff <code>{patch.file}</code>
      </summary>
      <pre tabIndex={0} aria-label={`Diff for ${patch.file}`}>
        <code>
          {lines.map((line, index) => (
            <span key={index} className={diffTone.get(line.charAt(0))}>
              {line}
              {(index < lines.length - 1 || patch.diff.endsWith("\n")) && "\n"}
            </span>
          ))}
        </code>
      </pre>
    </details>
  );
}

function ToolInput({ detail, preview = false }: { detail: string; preview?: boolean }): React.JSX.Element {
  const args = detail.startsWith("{") && parseObject(detail);
  const className = preview ? "transcript-input transcript-preview" : "transcript-input";

  if (!args) return <code className={className}>{detail}</code>;

  return (
    <span className={className}>
      {Object.entries(args).map(
        ([name, value]) =>
          (isString(value) || isNumber(value)) && (
            <span className="transcript-arg" key={name}>
              <small>{name}</small>
              <code>{value}</code>
            </span>
          ),
      )}
    </span>
  );
}

function CallDetail({ call, editing }: { call: ToolCall; editing: boolean }): React.JSX.Element {
  return (
    <>
      {call.detail && <ToolInput detail={call.detail} />}
      {call.patches.map((patch) => (
        <FileDiff key={patch.file} patch={patch} />
      ))}
      {editing && !call.patches.length && (
        <small className="transcript-missing">No diff in the published record.</small>
      )}
      {!editing && !call.detail && <small className="transcript-missing">Arguments unavailable in this record.</small>}
    </>
  );
}

export function TranscriptTool({ activity, calls }: { activity: string; calls: ToolCall[] }): React.JSX.Element {
  const [tool, status] = activity.split(" ");
  const editing = ["edit", "patch", "apply_patch", "write"].includes(tool);

  const heading = (
    <span className="transcript-tool__heading">
      <strong>{toolNames.get(tool) ?? tool}</strong>
      {calls.length > 1 && <span className="transcript-count">{calls.length} calls</span>}
      <span className={`transcript-status transcript-status--${status}`}>{status}</span>
    </span>
  );

  if (calls.length === 1)
    return (
      <div className="session-tool">
        {heading}
        <CallDetail call={calls[0]} editing={editing} />
      </div>
    );

  return (
    <details className="session-tool">
      <summary>
        {heading}
        {calls[0].detail && <ToolInput detail={calls[0].detail} preview />}
      </summary>
      <ol aria-label="Tool call details">
        {calls.map((call, index) => (
          <li key={index}>
            <CallDetail call={call} editing={editing} />
          </li>
        ))}
      </ol>
    </details>
  );
}
