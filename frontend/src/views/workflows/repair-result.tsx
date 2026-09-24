import type { ReactNode } from "react";

import type { ExecutionArtifact } from "@monitor/lib/dashboard-types";
import "@monitor/views/workflows/repair-result.css";

type Commit = NonNullable<ExecutionArtifact["commits"]>[number];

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

// Older agent results sometimes put the commit JSON inside the summary itself.
const legacyResult = (summary: string): { body: string; title?: string; commits?: Commit[] } => {
  let body = summary.trim();
  let commits: Commit[] | undefined;
  const marker = /\bcommits:\s*(?=\[)/gi;
  const matches = [...body.matchAll(marker)];
  const last = matches.at(-1);

  if (last?.index !== undefined) {
    try {
      const parsed: unknown = JSON.parse(body.slice(last.index + last[0].length));

      if (Array.isArray(parsed) && parsed.every(isCommit)) {
        commits = parsed;
        body = body.slice(0, last.index).trim();
      }
    } catch {
      // Keep the original text when the tail is not a complete commit array.
    }
  }

  let title: string | undefined;
  const titled = /^pr_title:\s*([^\n]+)\n(?:body:\s*)?/i.exec(body);

  if (titled) {
    title = titled[1].trim();
    body = body.slice(titled[0].length).trim();
  }

  return { body, title, commits };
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
  <div className="repair-result-prose">
    {text
      .split(/\n\s*\n/)
      .filter(Boolean)
      .map((paragraph, index) => (
        <p key={index}>{inline(paragraph.replace(/\n/g, " "))}</p>
      ))}
  </div>
);

export const RepairResult = ({ artifact }: { artifact: ExecutionArtifact }): React.JSX.Element | null => {
  if (!artifact.summary && !artifact.pr_title && !artifact.commits?.length) return null;

  const legacy = legacyResult(artifact.summary ?? "");
  const title = artifact.pr_title || legacy.title;
  const commits = artifact.commits?.length ? artifact.commits : legacy.commits;
  let body = legacy.body;

  if (title && body.toLowerCase().startsWith(`pr_title: ${title}`.toLowerCase()))
    body = body.slice(`pr_title: ${title}`.length).trim();

  if (body.toLowerCase().startsWith("body:")) body = body.slice(5).trim();

  if (title && commits?.length) {
    body = body.replace(`Proposed title: \`${title}\``, "").trim();
    body = body.replace(/\bCommits:\s*\d+\.[\s\S]*$/i, "").trim();
  }

  return (
    <div className="repair-result">
      {title && (
        <section className="repair-result-section">
          <h6>Proposed pull request</h6>
          <p className="repair-result-title">{title}</p>
        </section>
      )}
      {body && (
        <section className="repair-result-section">
          {(title || commits?.length) && <h6>Summary</h6>}
          <Prose text={body} />
        </section>
      )}
      {!!commits?.length && (
        <section className="repair-result-section">
          <h6>Commits · {commits.length}</h6>
          <ol className="repair-result-commits">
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
        </section>
      )}
    </div>
  );
};
