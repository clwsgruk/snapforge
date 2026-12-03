import { useEffect, useRef } from "react";

import { AppLink } from "@monitor/app/router";
import { DetailPanelClose, DetailPanelHeader } from "@monitor/components/detail-panel";
import { StatusIndicator } from "@monitor/components/status-indicator";
import type { SnapshotOperation } from "@monitor/lib/dashboard-types";
import { relativeTime } from "@monitor/lib/format";
import { latestActionsRunURL } from "@monitor/views/workflows/lib/operation-graph";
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
import { OperationLink } from "@monitor/views/workflows/operation-link";
import { PhaseList } from "@monitor/views/workflows/operation-phases";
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
  revision,
}: OperationDetailViewProps): React.JSX.Element => {
  const heading = useRef<HTMLHeadingElement>(null);

  useEffect(() => {
    const opener = document.activeElement;

    return (): void => {
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus({ preventScroll: true });
    };
  }, []);

  useEffect(() => {
    if (selectedID && (expanded || heading.current?.closest('[role="dialog"]'))) {
      heading.current?.focus({ preventScroll: true });
    }
  }, [expanded, selectedID]);

  useEffect(() => {
    const closeOnEscape = (event: KeyboardEvent): void => {
      if (!expanded && event.key === "Escape") onClose();
    };

    window.addEventListener("keydown", closeOnEscape);

    return (): void => window.removeEventListener("keydown", closeOnEscape);
  }, [expanded, onClose]);

  const runURL = operation ? latestActionsRunURL(operation) : undefined;
  const reason = operation && operationReason(operation);
  const durableEvidence = operation?.public_evidence ?? [];
  const directEvidence = operation ? artifactEvidence(operation.evidence ?? [], operation) : [];
  const stagingLabel = operation ? repairStagingLabel(operation) : undefined;
  const runLabel = operation?.owner && operation.phases.length === 0 ? "Open owning Actions run" : "Open Actions run";

  const missingRunLabel =
    operation?.status === "pending" ? "No owning Actions run was recorded." : "No Actions run linked.";

  const receipts = operation?.receipts ?? [];
  const Heading = expanded ? "h2" : "h3";

  return (
    <div className={`operation-detail-layer${expanded ? " operation-detail-layer--expanded" : ""}`}>
      <section
        aria-labelledby="operation-detail-title"
        className={`detail-panel operation-detail${expanded ? " operation-detail--expanded" : ""}`}
        role={expanded ? "region" : "dialog"}
      >
        <DetailPanelHeader className="operation-detail__header">
          <div>
            <span className="eyebrow">{operation ? operationScope(operation) : "Data-branch operation"}</span>
            <Heading id="operation-detail-title" ref={heading} tabIndex={-1}>
              {operation ? `${operationTitle(operation)} operation` : "Operation details"}
            </Heading>
          </div>
          <div className="operation-detail__actions">
            {expanded ? (
              <AppLink className="detail-mode-link" href={operationHref(selectedID, false)}>
                Collapse to fly-out
              </AppLink>
            ) : (
              <AppLink className="detail-mode-link" href={operationHref(selectedID, true)}>
                Open full screen
              </AppLink>
            )}
            <DetailPanelClose label={expanded ? `Back to ${indexLabel}` : "Close operation details"} onClick={onClose}>
              {expanded ? `Back to ${indexLabel}` : undefined}
            </DetailPanelClose>
          </div>
        </DetailPanelHeader>
        <div className="detail-panel__body operation-detail__body">
          {!operation && (
            <div className="notification negative" role="alert">
              Operation <code>{selectedID}</code> is not present in this snapshot.
            </div>
          )}
          {operation && (
            <>
              <div className="operation-outcome">
                <StatusIndicator tone={operationTone(operation)} label={humanize(operation.status)} />
                <strong>{operationLabel(operation)}</strong>
              </div>
              {reason && <p className="operation-reason">{reason}</p>}
              {operation.reason && operation.reason !== reason && (
                <details className="operation-reason">
                  <summary>Recorded diagnostic</summary>
                  <p>{operation.reason}</p>
                </details>
              )}
              {stagingLabel && <p className="operation-reason">{stagingLabel}</p>}
              <div className="operation-run-link">
                {runURL ? <OperationLink url={runURL}>{runLabel}</OperationLink> : <span>{missingRunLabel}</span>}
              </div>
              {durableEvidence.length > 0 && revision && <RepairEvidence operation={operation} revision={revision} />}
              <dl className="operation-facts">
                <div>
                  <dt>Operation ID</dt>
                  <dd>{operation.id}</dd>
                </div>
                <div>
                  <dt>Kind</dt>
                  <dd>{operationTitle(operation)}</dd>
                </div>
                <div>
                  <dt>Outcome</dt>
                  <dd>{operation.outcome ? humanize(operation.outcome) : "Not recorded"}</dd>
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
              </dl>
              <OperationLineage operation={operation} operationHref={operationHref} operations={operations} />
              <div
                className={`operation-retry${
                  operation.operator_retry_allowed ? " operation-retry--allowed" : " operation-retry--unavailable"
                }`}
              >
                <strong>
                  {operation.operator_retry_allowed ? "Operator retry allowed" : "Operator retry unavailable"}
                </strong>
                <p>
                  {operation.operator_retry_allowed
                    ? "The recorded outcome is eligible for an operator retry. Controls are provided by the guarded decision path."
                    : "The recorded outcome does not permit an operator retry."}
                </p>
              </div>
              {operation.kind === "repair" && (
                <RepairAttempts controllerRepository={controllerRepository} operation={operation} />
              )}
              <section className="operation-phases" aria-labelledby="operation-phases-heading">
                <h3 id="operation-phases-heading">Actions phases</h3>
                {operation.phases.length > 0 ? (
                  <PhaseList phases={operation.phases} />
                ) : (
                  <p>No Actions phases recorded.</p>
                )}
              </section>
              {directEvidence.length > 0 && (
                <section className="operation-evidence" aria-labelledby="operation-evidence-heading">
                  <h3 id="operation-evidence-heading">Operation evidence</h3>
                  <EvidenceList
                    controllerRepository={controllerRepository}
                    evidence={directEvidence}
                    operation={operation}
                  />
                </section>
              )}
              {receipts.length > 0 && (
                <section className="operation-receipts" aria-labelledby="operation-receipts-heading">
                  <h3 id="operation-receipts-heading">Receipts</h3>
                  <ReceiptList receipts={receipts} />
                </section>
              )}
            </>
          )}
        </div>
      </section>
    </div>
  );
};
