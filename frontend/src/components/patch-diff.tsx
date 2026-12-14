import "./patch-diff.css";

// Count both sides so a deleted patch's own headers keep their outer +/- colour.
function lineStyles(): (line: string) => string | undefined {
  let remaining = 0;

  return (line) => {
    if (line.startsWith("diff --git ")) {
      remaining = 0;

      return "diff-file";
    }

    const hunk = /^@@ -\d+(?:,(\d+))? \+\d+(?:,(\d+))? @@/.exec(line);

    if (hunk) {
      remaining = Number(hunk.at(1) ?? 1) + Number(hunk.at(2) ?? 1);

      return "diff-hunk";
    }

    if (remaining <= 0 && (line.startsWith("--- ") || line.startsWith("+++ "))) return "diff-path";

    if (line.startsWith(" ")) remaining -= 2;

    if (!line.startsWith("+") && !line.startsWith("-")) return undefined;

    remaining -= 1;

    return line.startsWith("+") ? "diff-add" : "diff-remove";
  };
}

// Group consecutive lines of one colour so large additions need only one span.
function highlightedDiff(text: string): React.JSX.Element[] {
  const blocks: React.JSX.Element[] = [];
  let start = 0;
  let tone: string | undefined;
  const lineTone = lineStyles();

  for (const match of text.matchAll(/[^\n]+\n?|\n/g)) {
    const next = lineTone(match[0]);

    if (tone === next) continue;

    if (start < match.index)
      blocks.push(
        <span key={start} className={tone}>
          {text.slice(start, match.index)}
        </span>,
      );

    tone = next;
    start = match.index;
  }

  blocks.push(
    <span key={start} className={tone}>
      {text.slice(start)}
    </span>,
  );

  return blocks;
}

export function PatchDiff({ text, label }: { text: string; label: string }): React.JSX.Element {
  return (
    <pre className="patch-diff" tabIndex={0} aria-label={label}>
      <code>{highlightedDiff(text)}</code>
    </pre>
  );
}
