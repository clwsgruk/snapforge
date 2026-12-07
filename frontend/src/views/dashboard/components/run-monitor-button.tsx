import { Button } from "@canonical/react-ds-global";
import { useState } from "react";

import { AppLink } from "@monitor/app/router";
import type { Dashboard } from "@monitor/lib/dashboard-types";
import { newActionRequestID, submitAction } from "@monitor/lib/submit-action";
import { MonitorRequestToast } from "@monitor/views/dashboard/components/monitor-request-toast";
import { controlFor } from "@monitor/views/dashboard/hooks/use-decision-requests";

type MonitorRequest = { state: "sending" | "submitted"; id: string } | { state: "failed"; id: string; message: string };

type RunMonitorProps = { dashboard: Dashboard; refreshFailed: boolean; onSubmitted: () => void };

export const RunMonitorButton = ({ dashboard, refreshFailed, onSubmitted }: RunMonitorProps): React.JSX.Element => {
  const [request, setRequest] = useState<MonitorRequest | null>(null);
  const control = controlFor(dashboard.allowed_controls, "scan-now", "");
  const scan = request && dashboard.operations.find((op) => op.kind === "scan" && op.request_id === request.id);
  const readOnly = refreshFailed || dashboard.stale || !dashboard.trusted || !dashboard.mutations_enabled;
  const disabled = readOnly || !dashboard.csrf_token || !control?.enabled || (request?.state === "submitted" && !scan);
  const sending = request?.state === "sending";

  const runMonitor = async (): Promise<void> => {
    if (disabled || sending || !dashboard.csrf_token) return;

    const id = request?.state === "failed" ? request.id : newActionRequestID();

    setRequest({ state: "sending", id });

    try {
      await submitAction({ action: "scan-now", request_id: id }, dashboard.csrf_token);
      setRequest({ state: "submitted", id });
      onSubmitted();
    } catch (error) {
      setRequest({ state: "failed", id, message: error instanceof Error ? error.message : "Monitor request failed." });
    }
  };

  return (
    <>
      <div className="app-header__actions">
        <Button
          anticipation="constructive"
          importance="primary"
          disabled={disabled}
          loading={sending}
          title={control?.reason}
          onClick={() => void runMonitor()}
        >
          Run monitor
        </Button>
        {request?.state === "submitted" && scan && (
          <AppLink className="app-link" href={`/workflows?operation=${encodeURIComponent(scan.id)}`}>
            View scan
          </AppLink>
        )}
      </div>
      {request?.state === "failed" && (
        <p className="app-header__feedback" role="alert">
          {request.message}
        </p>
      )}
      <div className="monitor-request-notifications" role="status">
        {request?.state === "submitted" && <MonitorRequestToast key={request.id} requestID={request.id} />}
      </div>
    </>
  );
};
