const responseError = async (response: Response, fallback: string): Promise<Error> => {
  const body: unknown = await response.json().catch(() => null);

  if (typeof body === "object" && body !== null && "error" in body && typeof body.error === "string") {
    return new Error(body.error);
  }

  return new Error(fallback);
};

const executionID = async (response: Response, fallback: string): Promise<string> => {
  if (!response.ok) throw await responseError(response, fallback);

  const result: unknown = await response.json();

  if (
    typeof result !== "object" ||
    result === null ||
    !("execution_id" in result) ||
    typeof result.execution_id !== "string"
  ) {
    throw new Error("Run response did not include an execution ID.");
  }

  return result.execution_id;
};

export const startDiscoveryRun = async (csrfToken: string): Promise<string> => {
  const response = await fetch("/api/v1/runs", {
    method: "POST",
    credentials: "same-origin",
    headers: { "X-CSRF-Token": csrfToken },
  });

  return executionID(response, `Run request failed with HTTP ${response.status}.`);
};

export const cancelExecution = async (id: string, csrfToken: string): Promise<void> => {
  const response = await fetch(`/api/v1/executions/${encodeURIComponent(id)}/cancel`, {
    method: "POST",
    credentials: "same-origin",
    headers: { "X-CSRF-Token": csrfToken },
  });

  if (!response.ok) {
    throw await responseError(response, `Cancellation failed with HTTP ${response.status}.`);
  }
};

export const rerunGitHubWorkflow = async (id: string, csrfToken: string): Promise<string> => {
  const response = await fetch(`/api/v1/executions/${encodeURIComponent(id)}/rerun`, {
    method: "POST",
    credentials: "same-origin",
    headers: { "X-CSRF-Token": csrfToken },
  });

  return executionID(response, `Rerun failed with HTTP ${response.status}.`);
};

export const retryRemediation = async (id: string, csrfToken: string, guidance: string): Promise<string> => {
  const response = await fetch(`/api/v1/executions/${encodeURIComponent(id)}/retry-remediation`, {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", "X-CSRF-Token": csrfToken },
    body: JSON.stringify({ guidance }),
  });

  return executionID(response, `Remediation retry failed with HTTP ${response.status}.`);
};
