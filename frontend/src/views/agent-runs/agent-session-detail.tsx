import { useCallback } from "react";

import { AppLink, followDetail } from "@monitor/app/router";
import { EvidenceFile, evidenceURL } from "@monitor/components/evidence-file";
import { usePolledResource } from "@monitor/hooks/use-polled-resource";
import type { PublicEvidence } from "@monitor/lib/dashboard-types";
import { isJsonObject, isNumber, isString, type JsonValue } from "@monitor/lib/json";
import { humanize } from "@monitor/views/workflows/lib/operation-presentation";

import { SessionTranscript } from "./session-transcript";
import "./agent-runs.css";

type Session = {
  model: string;
  cost_usd: number | null;
  status: string;
  result: string;
  transcript: string;
  transcript_format?: string;
};

const isSession = (value: JsonValue): value is Session => {
  if (!isJsonObject(value)) return false;

  const metadata =
    isString(value.model) && (value.cost_usd === null || isNumber(value.cost_usd)) && isString(value.status);

  return (
    (value.transcript_format === undefined || value.transcript_format === "indented-v1") &&
    metadata &&
    isString(value.result) &&
    isString(value.transcript)
  );
};

const readSession = async (url: string, signal: AbortSignal): Promise<Session> => {
  const response = await fetch(url, { signal });

  if (!response.ok) throw new Error("Session unavailable");

  const value: JsonValue = await response.json();

  if (!isSession(value)) throw new Error("Invalid session record");

  return value;
};

const usd = new Intl.NumberFormat("en-US", { style: "currency", currency: "USD", maximumSignificantDigits: 8 });

export const AgentSessionDetail = ({
  operation,
  operationHref,
  revision,
  file,
  prompt,
}: {
  operation: string;
  operationHref: string;
  revision: string;
  file: PublicEvidence;
  prompt?: PublicEvidence;
}): React.JSX.Element => {
  const url = evidenceURL(operation, file.ref.digest, revision);
  const read = useCallback((signal: AbortSignal) => readSession(url, signal), [url]);

  const { data: session, error, refresh } = usePolledResource(url, read, "Session unavailable", null);

  return (
    <>
      {error && (
        <p role="alert">
          The session could not be loaded.{" "}
          <button className="inline-link" type="button" onClick={refresh}>
            Retry
          </button>
        </p>
      )}
      {!error && !session && <p role="status">Loading session…</p>}
      {session && (
        <>
          <section className="agent-run-result">
            <h3>Result</h3>
            <strong>{humanize(session.status)}</strong>
            {session.result && <pre tabIndex={0}>{session.result}</pre>}
          </section>
          <dl className="history-facts">
            <div>
              <dt>Model</dt>
              <dd>{session.model}</dd>
            </div>
            <div>
              <dt>Session cost (USD)</dt>
              <dd>{session.cost_usd === null ? "Not reported" : usd.format(session.cost_usd)}</dd>
            </div>
          </dl>
        </>
      )}
      <AppLink followHref={followDetail} className="app-link" href={operationHref}>
        View owning operation
      </AppLink>
      {session && (
        <section className="agent-run-section">
          <h3>Transcript</h3>
          {prompt && (
            <EvidenceFile label="System and user prompt" item={prompt} operation={operation} revision={revision} />
          )}
          <SessionTranscript text={session.transcript} indented={session.transcript_format === "indented-v1"} />
        </section>
      )}
    </>
  );
};
