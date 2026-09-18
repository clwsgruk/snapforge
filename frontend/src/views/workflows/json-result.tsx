type JSONResultProps = {
  value: unknown;
};

const tokenPattern =
  /("(?:\\.|[^"\\])*")(?=\s*:)|("(?:\\.|[^"\\])*")|\b(true|false|null)\b|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?/g;

const highlightLine = (source: string, line: number): React.ReactNode[] => {
  const content: React.ReactNode[] = [];
  let offset = 0;

  for (const match of source.matchAll(tokenPattern)) {
    const index = match.index;

    if (index > offset) content.push(source.slice(offset, index));

    let kind = "number";

    if (match[1]) kind = "key";
    else if (match[2]) kind = "string";
    else if (match[3]) kind = match[3] === "null" ? "null" : "boolean";

    content.push(
      <span className={`json-token json-token--${kind}`} key={`${line}:${index}:${kind}`}>
        {match[0]}
      </span>,
    );
    offset = index + match[0].length;
  }

  if (offset < source.length) content.push(source.slice(offset));

  return content;
};

export const JSONResult = ({ value }: JSONResultProps): React.JSX.Element => {
  const source = JSON.stringify(value, null, 2);

  return (
    <pre className="json-result" aria-label="JSON result">
      <code>
        {source.split("\n").map((line, index) => (
          <span className="json-line" key={index}>
            {highlightLine(line, index)}
          </span>
        ))}
      </code>
    </pre>
  );
};
