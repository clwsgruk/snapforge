import { Button } from "@canonical/react-ds-global";
import { useCallback, useEffect, useRef } from "react";
import { createPortal } from "react-dom";

import { AppLink } from "@monitor/app/router";
import { usePolledResource } from "@monitor/hooks/use-polled-resource";

import { githubLink, readMatch, utcDate } from "./analytics-api";
import { MatchingEvidence } from "./matching-evidence";

export const MatchDetail = ({
  id,
  onClose,
  onSelect,
}: {
  id: string;
  onClose: () => void;
  onSelect: (id: number) => void;
}): React.JSX.Element => {
  const dialog = useRef<HTMLDialogElement>(null);
  const read = useCallback((signal: AbortSignal) => readMatch(id, signal), [id]);
  const { data, error } = usePolledResource(id, read, "Matching evidence could not be loaded.");

  useEffect(() => {
    const previous = document.activeElement;
    const element = dialog.current;

    element?.showModal();

    return (): void => {
      element?.close();

      if (previous instanceof HTMLElement) previous.focus();
    };
  }, []);

  const evaluation = data?.evaluation;
  const match = evaluation?.matches.find((item) => item.id === Number(id));
  const jobURL = githubLink(evaluation?.attempt.job_url ?? "");
  const attemptURL = githubLink(evaluation?.attempt.attempt_url ?? "");

  return createPortal(
    <dialog
      ref={dialog}
      className="analytics-drawer"
      aria-labelledby="match-detail-title"
      onCancel={(event) => {
        event.preventDefault();
        onClose();
      }}
    >
      <header>
        <div>
          <span className="analytics-eyebrow">Classifier match</span>
          <h2 id="match-detail-title">{match?.classifier ?? "Matching evidence"}</h2>
        </div>
        <Button type="button" autoFocus onClick={onClose} aria-label="Close matching evidence">
          Close
        </Button>
      </header>
      <div className="analytics-drawer-content">
        {error && <p role="alert">{error}</p>}
        {!data && !error && <p role="status">Loading matching evidence…</p>}
        {evaluation && match && (
          <>
            <p>{match.summary}</p>
            <dl className="analytics-detail-facts">
              <div>
                <dt>Repository</dt>
                <dd>{evaluation.attempt.repository}</dd>
              </div>
              <div>
                <dt>Job</dt>
                <dd>
                  {evaluation.attempt.job_name || evaluation.attempt.job_id} · attempt {evaluation.attempt.run_attempt}
                </dd>
              </div>
              <div>
                <dt>Failure time</dt>
                <dd>
                  {utcDate(evaluation.attempt.failed_at)} UTC ({evaluation.attempt.time_source})
                </dd>
              </div>
              <div>
                <dt>Classification</dt>
                <dd>
                  {match.disposition} · {Math.round(match.confidence * 100)}% confidence · {match.role}
                </dd>
              </div>
              <div>
                <dt>Family and policy</dt>
                <dd>
                  {match.family || "Historical family unavailable"} · {evaluation.policy_revision}
                </dd>
              </div>
              <div>
                <dt>Assessment</dt>
                <dd>
                  {evaluation.origin} · evidence v{evaluation.evidence_version || "unknown"}
                </dd>
              </div>
              <div>
                <dt>Commit</dt>
                <dd>
                  <code>{evaluation.attempt.head_sha || "Unavailable"}</code>
                </dd>
              </div>
            </dl>
            <nav aria-label="Failure links" className="analytics-actions">
              {jobURL && (
                <a href={jobURL} target="_blank" rel="noreferrer">
                  View failed job ↗
                </a>
              )}
              {attemptURL && (
                <a href={attemptURL} target="_blank" rel="noreferrer">
                  View workflow attempt ↗
                </a>
              )}
              {evaluation.execution_id && (
                <AppLink href={`/workflows/runs/${encodeURIComponent(evaluation.execution_id)}`}>
                  View Snapforge run
                </AppLink>
              )}
              {!jobURL && !attemptURL && <span>Verified external failure links are unavailable.</span>}
            </nav>
            {!evaluation.complete && (
              <p className="notification caution">
                Incomplete evidence: {evaluation.incomplete_reasons.join(", ")}. The match remains counted.
              </p>
            )}
            <MatchingEvidence evaluation={evaluation} match={match} />
            <section className="analytics-decision">
              <h3>Final run decision</h3>
              <p>
                <strong>{evaluation.run_decision.Disposition}</strong> ·{" "}
                {evaluation.run_decision.Authoritative ? "authoritative" : "requires review"}
              </p>
              <p>{evaluation.run_decision.Summary}</p>
              <p>
                Job decision: {evaluation.job_decision.ClassifierID} · {evaluation.job_decision.Disposition}
              </p>
              <p>
                Recovery constraints:{" "}
                {evaluation.run_decision.Constraints?.map((value) => value || "ordinary").join(", ") || "none recorded"}
              </p>
            </section>
            <h3>All matches on this job</h3>
            <ul className="analytics-breakdown">
              {evaluation.matches.map((item) => (
                <li key={item.id}>
                  <Button
                    type="button"
                    variant="link"
                    className="analytics-inline-action"
                    aria-current={item.id === match.id ? "true" : undefined}
                    onClick={() => onSelect(item.id)}
                  >
                    {item.classifier}
                  </Button>
                  <span>
                    {item.role} · {item.disposition}
                  </span>
                </li>
              ))}
            </ul>
            <details>
              <summary>
                Evaluation history ({data.history.length}
                {data.history.length === 100 ? "+" : ""})
              </summary>
              <p>Later evaluations do not replace the original counted assessment.</p>
              <ul>
                {data.history.map((item) => (
                  <li key={item.id}>
                    {utcDate(item.recorded_at)} UTC · {item.policy_revision} · {item.origin} · {item.status}
                    {item.error && `: ${item.error}`}
                  </li>
                ))}
              </ul>
            </details>
          </>
        )}
      </div>
    </dialog>,
    document.body,
  );
};
