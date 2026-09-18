import { Fragment } from "react";

import type { Evaluation, Match } from "./analytics-types";

export const MatchingEvidence = ({
  evaluation,
  match,
}: {
  evaluation: Evaluation;
  match: Match;
}): React.JSX.Element => {
  const input = evaluation.input;
  const references = match.references ?? [];

  return (
    <>
      <h3>Matching evidence</h3>
      <p className="analytics-evidence-description">
        Supporting lines and context retained by the classifier. Repeated text can have several references; these are
        not exact trigger spans.
      </p>
      <pre className="analytics-evidence">
        {match.evidence.length ? match.evidence.join("\n") : "No matching excerpt was recorded."}
      </pre>
      <details className="analytics-provenance">
        <summary>Evidence provenance</summary>
        <p className="analytics-note">
          {evaluation.redacted ? "Credential-like values were redacted." : "Display redaction applied."} Input digest:{" "}
          <code>{evaluation.digest}</code>
        </p>
      </details>
      {evaluation.input_expired && (
        <p role="status">Expanded input has expired. Matching excerpts and counts remain available.</p>
      )}
      {!evaluation.input_expired && input && (
        <details>
          <summary>Expanded classifier input</summary>
          <p className="analytics-evidence-description">
            Original line numbers are shown when available. Gaps separate non-contiguous segments.
          </p>
          <div className="analytics-input">
            {(input.lines ?? []).map((line, index) => {
              const source = input.line_sources?.[index];
              const previous = input.line_sources?.[index - 1];

              const gap =
                previous && source && (previous.segment !== source.segment || previous.line + 1 !== source.line);

              const matching =
                source &&
                references.some(
                  (ref) => ref.Kind === "log" && ref.Line === source.line && ref.Segment === source.segment,
                );

              return (
                <Fragment key={index}>
                  {gap && <div className="analytics-gap">… gap in retained input …</div>}
                  <div className={matching ? "analytics-input-line is-matching" : "analytics-input-line"}>
                    <span aria-label={source ? `Line ${source.line}` : "Line number unavailable"}>
                      {source?.line ?? "?"}
                    </span>
                    <code>{line}</code>
                  </div>
                </Fragment>
              );
            })}
          </div>
          {(input.annotations?.length ?? 0) > 0 && <h4 className="analytics-annotations-title">Annotations</h4>}
          {(input.annotations ?? []).map((annotation, index) => (
            <pre className="analytics-evidence" key={index}>
              {index + 1}. {annotation}
            </pre>
          ))}
        </details>
      )}
      {!evaluation.input_expired && !input && <p>Expanded input is unavailable for this assessment.</p>}
    </>
  );
};
