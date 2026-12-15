import { type ReactNode, useMemo } from "react";

import { withRevision } from "@monitor/app/revision-url";
import { returnToDetail, useLocation } from "@monitor/app/router";
import { DetailSections } from "@monitor/components/detail-sections";
import { HistoryDetail } from "@monitor/components/history-detail";
import { StatusIndicator } from "@monitor/components/status-indicator";
import type { SnapshotOperation } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { sessionsFor } from "@monitor/views/agent-runs/agent-run";
import { SessionCards, useOperationSessions } from "@monitor/views/agent-runs/operation-sessions";
import { AgentUsage } from "@monitor/views/agent-runs/session-review";
import { EventCards } from "@monitor/views/audit-log/event-detail";
import {
  humanize,
  operationLabel,
  operationScope,
  operationTitle,
  operationTone,
} from "@monitor/views/workflows/lib/operation-presentation";
import { artifactEvidence, EvidenceList } from "@monitor/views/workflows/operation-evidence";
import { OperationLineage } from "@monitor/views/workflows/operation-lineage";
import { WorkflowRuns } from "@monitor/views/workflows/operation-phases";
import { ReceiptList } from "@monitor/views/workflows/operation-receipts";
import { RepairAttempts } from "@monitor/views/workflows/repair-attempts";
import { RepairEvidence } from "@monitor/views/workflows/repair-evidence";

import { repairRounds, visibleFiles } from "./lib/repair-rounds";
import { repairState, RepairSummary } from "./repair-summary";
import { RepairTranscript, transcriptURL } from "./repair-transcript";
import "@monitor/views/workflows/operation-detail.css";

type OperationDetailViewProps = {
  operation: SnapshotOperation | undefined;
  operations: SnapshotOperation[];
  expanded: boolean;
  selectedID: string;
  operationHref: (id: string, expanded: boolean) => string;
  onClose: () => void;
  indexLabel?: string;
  returnRowID?: string;
  resultsID?: string;
  children?: ReactNode;
  controllerRepository?: string;
  revision?: string;
};

export const OperationDetailView = ({
  operation,
  operations,
  expanded,
  selectedID,
  operationHref,
  onClose,
  indexLabel = "operation history",
  controllerRepository,
  returnRowID,
  resultsID,
  children,
  revision,
}: OperationDetailViewProps): React.JSX.Element => {
  const { search, pathname } = useLocation();
  const transcript = new URLSearchParams(search).get("transcript");
  const mode = operationHref(selectedID, !expanded);

  return (
    <HistoryDetail
      kind="operation"
      status={operation && <StatusIndicator tone={operationTone(operation)} label={humanize(operation.status)} />}
      selectedID={selectedID}
      returnRowID={returnRowID}
      resultsID={resultsID}
      expanded={expanded}
      context={operation ? (operation.subject?.repository ?? operationScope(operation)) : "Data-branch operation"}
      title={operation ? `${operationTitle(operation)} operation` : "Operation details"}
      indexLabel={indexLabel}
      closeLabel="Close operation details"
      modeHref={transcript ? transcriptURL(withRevision(mode), transcript) : mode}
      onClose={onClose}
    >
      {children}
      {!operation && (
        <div className="notification negative" role="alert">
          Operation <code>{selectedID}</code> is not present in this snapshot.
        </div>
      )}
      {operation && (
        <OperationBody
          key={`${selectedID}/${revision}`}
          transcript={transcript}
          back={transcriptURL(pathname + search, null)}
          operation={operation}
          operations={operations}
          operationHref={operationHref}
          revision={revision}
          controllerRepository={controllerRepository}
        />
      )}
    </HistoryDetail>
  );
};

type BodyProps = Pick<
  OperationDetailViewProps,
  "operations" | "revision" | "operationHref" | "controllerRepository"
> & { operation: SnapshotOperation; transcript: string | null; back: string };

function OperationBody(props: BodyProps): React.JSX.Element {
  const { transcript, back, operation, operations, revision, operationHref, controllerRepository } = props;

  const { rounds, runs } = useMemo(() => {
    const attempts = repairRounds(operation, operations);
    const inherited = attempts.flatMap((round) => (round.source.id === operation.id ? [] : round.runs));

    return { rounds: attempts, runs: [...sessionsFor(operation), ...inherited] };
  }, [operation, operations]);

  const { data: sessions, refresh } = useOperationSessions(runs, revision);
  const byID = new Map(runs.map((run, index) => [run.id, { run, session: sessions?.[index] }]));
  const latestRun = rounds[0]?.runs.at(-1);
  const latestSession = latestRun && byID.get(latestRun.id)?.session;
  const reason = repairState(operation, rounds);
  const active = transcript && operation.kind === "repair" ? byID.get(transcript) : undefined;
  const tab = `Agent runs (${runs.length})`;
  const attemptProps = { revision, controllerRepository };

  const remaining = visibleFiles(operation, runs).filter(
    (file) => !rounds.some((round) => round.attempt.iteration === file.ref.iteration),
  );

  const repair = operation.kind === "repair";

  const overview = (
    <>
      {repair ? (
        <RepairSummary state={reason} operation={operation} rounds={rounds} session={latestSession} />
      ) : (
        <OperationOutcome operation={operation} reason={reason} />
      )}
      {sessions && <AgentUsage sessions={sessions.flatMap((s) => (s ? [s] : []))} total={runs.length} />}
      <RepairAttempts rounds={rounds.slice(0, 1)} latest {...attemptProps} />
      {!repair && <WorkflowRuns operation={operation} />}
      <RepairAttempts rounds={rounds.slice(1)} latest={false} {...attemptProps} />
      {!!operation.audit_events?.length && <EventCards events={operation.audit_events} />}
      {revision && remaining.length > 0 && (
        <RepairEvidence revision={revision} operation={operation} files={remaining} />
      )}
      <OperationEvidence operation={operation} controllerRepository={controllerRepository} />
      {repair && <WorkflowRuns operation={operation} />}
    </>
  );

  const record = (
    <OperationRecord reason={reason} operation={operation} operations={operations} operationHref={operationHref} />
  );

  return (
    <DetailSections
      linked={active && revision ? { label: tab, leave: () => returnToDetail(back) } : undefined}
      sections={[
        { label: "Overview", content: overview },
        ...(runs.length && revision
          ? [
              {
                label: tab,
                content: (
                  <>
                    {active && (
                      <RepairTranscript
                        key={active.run.id}
                        run={active.run}
                        session={active.session}
                        back={back}
                        retry={refresh}
                      />
                    )}
                    <SessionCards runs={runs} sessions={sessions} revision={revision} retry={refresh} />
                  </>
                ),
              },
            ]
          : []),
        { label: "Record", content: record },
      ]}
    />
  );
}

function OperationOutcome({ operation, reason }: { operation: SnapshotOperation; reason?: string }): React.JSX.Element {
  const label = operationLabel(operation);
  const repeatsStatus = [operation.status, "completed"].includes(label.toLowerCase());

  return (
    <>
      {(!reason || !repeatsStatus) && <p className="operation-outcome">{label}</p>}
      {reason && <p className="operation-reason">{reason}</p>}
    </>
  );
}

function OperationEvidence({
  operation,
  controllerRepository,
}: Pick<BodyProps, "operation" | "controllerRepository">): React.JSX.Element {
  const direct = artifactEvidence(operation.evidence ?? [], operation);

  return (
    <>
      {direct.length > 0 && (
        <section>
          <h3>Operation evidence</h3>
          <EvidenceList controllerRepository={controllerRepository} evidence={direct} operation={operation} />
        </section>
      )}
      {!!operation.receipts?.length && (
        <section>
          <h3>Receipts</h3>
          <ReceiptList receipts={operation.receipts} />
        </section>
      )}
    </>
  );
}

function OperationRecord({
  reason,
  operation,
  operations,
  operationHref,
}: Pick<BodyProps, "operation" | "operations" | "operationHref"> & { reason?: string }): React.JSX.Element {
  return (
    <>
      <dl className="history-facts">
        <div>
          <dt>Operation ID</dt>
          <dd>{operation.id}</dd>
        </div>
        <div>
          <dt>Updated</dt>
          <dd>
            <time dateTime={operation.updated_at} title={operation.updated_at}>
              {relativeTime(operation.updated_at)}
            </time>
          </dd>
        </div>
        {operation.request_id && (
          <div>
            <dt>Request ID</dt>
            <dd>{operation.request_id}</dd>
          </div>
        )}
        <div>
          <dt>Outcome</dt>
          <dd>{operation.outcome ? humanize(operation.outcome) : "Not recorded"}</dd>
        </div>
      </dl>
      {operation.reason && operation.reason !== reason && (
        <details>
          <summary>Recorded diagnostic</summary>
          <p>{operation.reason}</p>
        </details>
      )}
      <OperationLineage operation={operation} operations={operations} operationHref={operationHref} />
      <p>{operation.operator_retry_allowed ? "Operator retry allowed" : "Operator retry unavailable"}</p>
    </>
  );
}
