import type { ConfigurationSnapshot } from "@monitor/lib/dashboard-types";

const parseJSON = (text: string): unknown => JSON.parse(text) as unknown;
const isRecord = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null;

const isSnapshot = (value: unknown): value is ConfigurationSnapshot => {
  return (
    isRecord(value) &&
    typeof value.revision === "number" &&
    Array.isArray(value.settings) &&
    (value.recovery_error === undefined || typeof value.recovery_error === "string")
  );
};

const parseSnapshot = async (response: Response): Promise<ConfigurationSnapshot> => {
  const value = parseJSON(await response.text());

  if (!isSnapshot(value)) throw new Error("Configuration response was invalid.");

  return value;
};

const responseError = async (response: Response): Promise<Error> => {
  const value = await response
    .text()
    .then(parseJSON)
    .catch(() => null);

  const message = isRecord(value) && typeof value.error === "string" ? value.error : null;

  return new Error(message ?? `Configuration request failed (${response.status})`);
};

export const getConfiguration = async (signal?: AbortSignal): Promise<ConfigurationSnapshot> => {
  const response = await fetch("/api/v1/configuration", { headers: { Accept: "application/json" }, signal });

  if (!response.ok) throw await responseError(response);

  return parseSnapshot(response);
};

export const updateConfiguration = async (
  revision: number,
  changes: Record<string, unknown>,
  csrfToken: string,
  confirmWriteActions: boolean,
): Promise<ConfigurationSnapshot> => {
  const response = await fetch("/api/v1/configuration", {
    method: "PATCH",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", "X-CSRF-Token": csrfToken },
    body: JSON.stringify({ revision, changes, confirm_write_actions: confirmWriteActions }),
  });

  if (!response.ok) throw await responseError(response);

  return parseSnapshot(response);
};
