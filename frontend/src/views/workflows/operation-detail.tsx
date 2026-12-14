import type { ReactNode } from "react";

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
  operationReason,
  operationScope,
  operationTitle,
  operationTone,
  repairStagingLabel,
} from "@monitor/views/workflows/lib/operation-presentation";
import { artifactEvidence, EvidenceList } from "@monitor/views/workflows/operation-evidence";
import { OperationLineage } from "@monitor/views/workflows/operation-lineage";
import { WorkflowRuns } from "@monitor/views/workflows/operation-phases";
import { ReceiptList } from "@monitor/views/workflows/operation-receipts";
import { RepairAttempts } from "@monitor/views/workflows/repair-attempts";
import { RepairEvidence } from "@monitor/views/workflows/repair-evidence";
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
      modeHref={operationHref(selectedID, !expanded)}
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
> & { operation: SnapshotOperation };

function OperationBody({
  operation,
  operations,
  revision,
  operationHref,
  controllerRepository,
}: BodyProps): React.JSX.Element {
  const runs = sessionsFor(operation);
  const { data: sessions, refresh } = useOperationSessions(runs, revision);
  const reason = operationReason(operation);
  const label = operationLabel(operation);
  const repeatsStatus = [operation.status, "completed"].includes(label.toLowerCase());
  const staged = repairStagingLabel(operation);
  const direct = artifactEvidence(operation.evidence ?? [], operation);

  const files =
    operation.public_evidence?.filter(
      (file) => file.ref.kind !== "session" && !runs.some((run) => run.prompt === file),
    ) ?? [];

  const rounds = new Set(operation.kind === "repair" ? operation.attempts?.map((attempt) => attempt.iteration) : []);
  const remaining = files.filter((file) => !rounds.has(file.ref.iteration));
  const events = operation.audit_events ?? [];

  const overview = (
    <>
      {(!reason || !repeatsStatus) && <p className="operation-outcome">{label}</p>}
      {reason && <p className="operation-reason">{reason}</p>}
      {staged && <p>{staged}</p>}
      {sessions && <AgentUsage sessions={sessions.flatMap((s) => (s ? [s] : []))} total={runs.length} />}
      <WorkflowRuns operation={operation} />
      {events.length > 0 && <EventCards events={events} />}
      {operation.kind === "repair" && (
        <RepairAttempts
          controllerRepository={controllerRepository}
          operation={operation}
          files={files}
          revision={revision}
        />
      )}
      {revision && remaining.length > 0 && (
        <RepairEvidence revision={revision} operation={operation} files={remaining} />
      )}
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

  return (
    <DetailSections
      sections={[
        { label: "Overview", content: overview },
        ...(runs.length && revision
          ? [
              {
                label: `Agent runs (${runs.length})`,
                content: <SessionCards runs={runs} sessions={sessions} revision={revision} retry={refresh} />,
              },
            ]
          : []),
        {
          label: "Record",
          content: <OperationRecord operation={operation} operations={operations} operationHref={operationHref} />,
        },
      ]}
    />
  );
}

function OperationRecord({
  operation,
  operations,
  operationHref,
}: Pick<BodyProps, "operation" | "operations" | "operationHref">): React.JSX.Element {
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
      {operation.reason && operation.reason !== operationReason(operation) && (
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
