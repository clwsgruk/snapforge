import { Button } from "@canonical/react-ds-global";
import { useCallback, useEffect, useRef } from "react";
import { createPortal } from "react-dom";

import { AppLink } from "@monitor/app/router";
import { DetailPanelHeader, DetailPanelClose } from "@monitor/components/detail-panel";
import { StatusIndicator } from "@monitor/components/status-indicator";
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
  const heading = useRef<HTMLHeadingElement>(null);
  const read = useCallback((signal: AbortSignal) => readMatch(id, signal), [id]);
  const { data, error } = usePolledResource(id, read, "Matching evidence could not be loaded.");

  useEffect(() => {
    const previous = document.activeElement;
    const element = dialog.current;

    element?.showModal();
    heading.current?.focus({ preventScroll: true });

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
      className="detail-panel analytics-drawer"
      aria-labelledby="match-detail-title"
      onCancel={(event) => {
        event.preventDefault();
        onClose();
      }}
    >
      <DetailPanelHeader>
        <div>
          <span className="eyebrow">Classifier match</span>
          <h3 id="match-detail-title" ref={heading} tabIndex={-1}>
            {match?.classifier ?? "Matching evidence"}
          </h3>
        </div>
        <DetailPanelClose label="Close matching evidence" onClick={onClose} />
      </DetailPanelHeader>
      <div className="detail-panel__body analytics-drawer-content">
        {error && <p role="alert">{error}</p>}
        {!data && !error && <p role="status">Loading matching evidence…</p>}
        {evaluation && match && (
          <>
            <StatusIndicator
              tone={match.disposition === "unknown" ? "warning" : "information"}
              label={match.disposition}
            />
            <p className="analytics-match-summary">{match.summary}</p>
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
                <dd>{utcDate(evaluation.attempt.failed_at)} UTC</dd>
              </div>
              <div>
                <dt>Classification</dt>
                <dd>
                  {Math.round(match.confidence * 100)}% confidence · {match.role}
                </dd>
              </div>
            </dl>
            <details className="analytics-assessment">
              <summary>Assessment details</summary>
              <dl className="analytics-detail-facts">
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
                <div>
                  <dt>Failure time source</dt>
                  <dd>{evaluation.attempt.time_source}</dd>
                </div>
              </dl>
            </details>
            <nav aria-label="Failure links" className="analytics-failure-links">
              {jobURL && (
                <a className="app-link" href={jobURL} target="_blank" rel="noreferrer">
                  View failed job ↗
                </a>
              )}
              {attemptURL && (
                <a className="app-link" href={attemptURL} target="_blank" rel="noreferrer">
                  View workflow attempt ↗
                </a>
              )}
              {evaluation.execution_id && (
                <AppLink
                  className="app-link"
                  href={`/workflows/operations/${encodeURIComponent(evaluation.execution_id)}`}
                >
                  View Snapforge run
                </AppLink>
              )}
              {!jobURL && !attemptURL && <span>Verified external failure links are unavailable.</span>}
            </nav>
            {!evaluation.complete && (
              <p className="analytics-incomplete">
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
