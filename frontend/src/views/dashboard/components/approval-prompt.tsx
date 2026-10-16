import type { ReactNode } from "react";

type Commit = { subject: string; body: string; paths: string[] };

const isCommit = (value: unknown): value is Commit =>
  typeof value === "object" &&
  value !== null &&
  "subject" in value &&
  typeof value.subject === "string" &&
  "body" in value &&
  typeof value.body === "string" &&
  "paths" in value &&
  Array.isArray(value.paths) &&
  value.paths.every((path: unknown) => typeof path === "string");

const parseCommits = (text: string): Commit[] | undefined => {
  try {
    if (text.startsWith("[")) {
      const value: unknown = JSON.parse(text);

      return Array.isArray(value) && value.every(isCommit) ? value : undefined;
    }

    const quoted = [...text.matchAll(/(?:^|\s)\d+\.\s*`(\{[^`]+\})`/g)];

    if (quoted.length && !text.replace(/(?:^|\s)\d+\.\s*`\{[^`]+\}`/g, "").trim()) {
      const values: unknown[] = quoted.map((entry) => JSON.parse(entry[1]));

      return values.every(isCommit) ? values : undefined;
    }

    const lines = text
      .split(/\n/)
      .map((line) => line.trim())
      .filter(Boolean);

    const values: unknown[] = [];

    for (const line of lines) {
      const entry = /^\d+\.\s*(\{.*\})$/.exec(line);

      if (!entry) return undefined;

      values.push(JSON.parse(entry[1]));
    }

    return values.length > 0 && values.every(isCommit) ? values : undefined;
  } catch {
    return undefined;
  }
};

const parsePrompt = (summary: string): { title?: string; body: string; commits?: Commit[] } => {
  let body = summary.trim();
  let title: string | undefined;
  const titleMatch = /^PR title:\s*`([^`]+)`\s*/i.exec(body);

  if (titleMatch) {
    title = titleMatch[1];
    body = body.slice(titleMatch[0].length).trim();
  } else {
    const plainTitle = /^PR title:[ \t]*([^\n]+)(?:\n|$)/i.exec(body);

    if (plainTitle) {
      title = plainTitle[1].trim();
      body = body.slice(plainTitle[0].length).trim();
    }
  }

  let commits: Commit[] | undefined;
  const marker = /\bCommits:\s*(?=\[|\d+\.\s*`?\{)/gi;
  const last = [...body.matchAll(marker)].at(-1);

  if (last?.index !== undefined) {
    commits = parseCommits(body.slice(last.index + last[0].length).trim());

    if (commits) body = body.slice(0, last.index).trim();
  }

  return { title, body, commits };
};

const inline = (value: string): ReactNode[] => {
  const pieces: ReactNode[] = [];
  const pattern = /\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)|`([^`]+)`/g;
  let end = 0;

  for (const match of value.matchAll(pattern)) {
    const start = match.index ?? 0;

    if (start > end) pieces.push(value.slice(end, start));

    if (match[1] && match[2])
      pieces.push(
        <a key={start} href={match[2]} target="_blank" rel="noopener noreferrer">
          {match[1]}
        </a>,
      );
    else pieces.push(<code key={start}>{match[3]}</code>);

    end = start + match[0].length;
  }

  if (end < value.length) pieces.push(value.slice(end));

  return pieces;
};

const Prose = ({ text }: { text: string }): React.JSX.Element => (
  <div className="approval-prompt__prose">
    {text
      .split(/\n\s*\n/)
      .filter(Boolean)
      .map((paragraph, index) => (
        <p key={index}>{inline(paragraph.replace(/\n/g, " "))}</p>
      ))}
  </div>
);

export const ApprovalPrompt = ({ summary }: { summary: string }): React.JSX.Element => {
  const { title, body, commits } = parsePrompt(summary);

  return (
    <div className="approval-prompt">
      {title && (
        <div>
          <h4>Proposed pull request</h4>
          <p className="approval-prompt__title">{title}</p>
        </div>
      )}
      {body && (
        <div>
          {(title || commits) && <h4>Summary</h4>}
          <Prose text={body} />
        </div>
      )}
      {!!commits?.length && (
        <div>
          <h4>Commits · {commits.length}</h4>
          <ol className="approval-prompt__commits">
            {commits.map((commit, index) => (
              <li key={`${commit.subject}-${index}`}>
                <strong>{commit.subject}</strong>
                {commit.body && <Prose text={commit.body} />}
                {!!commit.paths.length && (
                  <details>
                    <summary>
                      {commit.paths.length} {commit.paths.length === 1 ? "file" : "files"}
                    </summary>
                    <ul>
                      {commit.paths.map((path) => (
                        <li key={path}>
                          <code>{path}</code>
                        </li>
                      ))}
                    </ul>
                  </details>
                )}
              </li>
            ))}
          </ol>
        </div>
      )}
    </div>
  );
};
