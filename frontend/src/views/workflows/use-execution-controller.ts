import { useCallback, useEffect, useRef, useState } from "react";

import { usePolledResource } from "@monitor/hooks/use-polled-resource";
import { cancelExecution, rerunGitHubWorkflow, retryRemediation } from "@monitor/views/workflows/lib/execution-actions";
import { getExecution } from "@monitor/views/workflows/lib/get-execution";

type ControllerInput = {
  selectedID: string | null;
  csrfToken?: string;
  onChanged: () => void;
  refreshHistory: () => void;
  selectExecution: (id: string) => void;
};

export const useExecutionController = ({
  selectedID,
  csrfToken,
  onChanged,
  refreshHistory,
  selectExecution,
}: ControllerInput): {
  detail: Awaited<ReturnType<typeof getExecution>> | null;
  error: { id: string; message: string } | null;
  busy: boolean;
  cancel: () => Promise<void>;
  rerun: () => Promise<void>;
  retryRemediation: (guidance: string) => Promise<void>;
} => {
  const read = useCallback((signal: AbortSignal) => getExecution(selectedID ?? "", signal), [selectedID]);
  const resource = usePolledResource(selectedID, read, "Execution details could not be loaded.");
  const pending = useRef(new Set<string>());
  const [busyIDs, setBusyIDs] = useState(new Set<string>());
  const [actionError, setActionError] = useState<{ id: string; message: string } | null>(null);
  const activeSelection = useRef(selectedID);

  useEffect(() => {
    activeSelection.current = selectedID;

    return (): void => {
      activeSelection.current = null;
    };
  }, [selectedID]);

  const mutate = async (kind: "cancel" | "rerun" | "retry-remediation", guidance = ""): Promise<void> => {
    const id = selectedID;

    if (!id || !resource.data || pending.current.has(id)) return;

    if (!csrfToken) {
      setActionError({ id, message: "Dashboard controls are unavailable because no request token was issued." });

      return;
    }

    pending.current.add(id);
    setBusyIDs(new Set(pending.current));
    setActionError(null);

    try {
      let nextID: string | void;

      if (kind === "cancel") nextID = await cancelExecution(id, csrfToken);
      else if (kind === "rerun") nextID = await rerunGitHubWorkflow(id, csrfToken);
      else nextID = await retryRemediation(id, csrfToken, guidance);

      resource.refresh();
      refreshHistory();
      onChanged();

      if (nextID && activeSelection.current === id) selectExecution(nextID);
    } catch (cause) {
      setActionError({
        id,
        message: cause instanceof Error ? cause.message : "Execution control request failed.",
      });
    } finally {
      pending.current.delete(id);
      setBusyIDs(new Set(pending.current));
    }
  };

  let error = selectedID && resource.error ? { id: selectedID, message: resource.error } : null;

  if (actionError?.id === selectedID) error = actionError;

  return {
    detail: resource.data,
    error,
    busy: selectedID !== null && busyIDs.has(selectedID),
    cancel: () => mutate("cancel"),
    rerun: () => mutate("rerun"),
    retryRemediation: (guidance) => mutate("retry-remediation", guidance),
  };
};
