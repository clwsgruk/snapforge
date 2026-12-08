import { parseObject, ReviewJSON, taskFocus } from "./review-json";

const taskSeparator = "\nTASK JSON:\n";
const schemaSeparator = "\n\nRESULT JSON SCHEMA:\n";

export function PromptReview({ text, showSchema = false }: { text: string; showSchema?: boolean }): React.JSX.Element {
  const end = text.indexOf(taskSeparator);
  const raw = text.slice(end + taskSeparator.length);
  const task = end >= 0 ? parseObject(raw) : undefined;

  if (!task) return <pre tabIndex={0}>{text}</pre>;

  const header = text.slice(0, end);
  const split = header.indexOf(schemaSeparator);
  const schema = split >= 0 ? parseObject(header.slice(split + schemaSeparator.length)) : undefined;

  return (
    <div className="prompt-review">
      <ReviewJSON label="Task JSON" original={raw} value={task} focus={taskFocus} />
      <details>
        <summary>Standard prompt · shared instructions</summary>
        <pre tabIndex={0}>{schema ? header.slice(0, split) : header}</pre>
      </details>
      {schema && (
        <details open={showSchema || undefined}>
          <summary>Expected result schema</summary>
          <ReviewJSON value={schema} label="JSON Schema" />
        </details>
      )}
    </div>
  );
}
