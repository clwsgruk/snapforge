import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import { emptyDashboard } from "@monitor/test-dashboard";
import { RunMonitorButton } from "@monitor/views/dashboard/components/run-monitor-button";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test.each([
  { stale: true },
  { trusted: false },
  { mutations_enabled: false },
  { csrf_token: undefined },
  { allowed_controls: [] },
  { allowed_controls: [{ action: "scan-now" as const, enabled: false }] },
])("blocks a scan when the dashboard cannot authorize it (%j)", (changes) => {
  const fetchMock = vi.fn<typeof fetch>();

  vi.stubGlobal("fetch", fetchMock);
  render(
    <RunMonitorButton
      dashboard={{ ...emptyDashboard, ...changes }}
      refreshFailed={false}
      onSubmitted={vi.fn<() => void>()}
    />,
  );

  const button = screen.getByRole("button", { name: "Run monitor" });

  expect(button).toBeDisabled();
  fireEvent.click(button);
  expect(fetchMock).not.toHaveBeenCalled();
});

test("retries an unacknowledged dispatch with the same request ID", async () => {
  const fetchMock = vi.fn<typeof fetch>().mockRejectedValue(new Error("Connection lost"));
  const onSubmitted = vi.fn<() => void>();

  // Match an operator host reached over HTTP, where randomUUID is unavailable.
  vi.stubGlobal("isSecureContext", false);
  vi.stubGlobal("crypto", { getRandomValues: globalThis.crypto.getRandomValues.bind(globalThis.crypto) });
  vi.stubGlobal("fetch", fetchMock);
  render(<RunMonitorButton dashboard={emptyDashboard} refreshFailed={false} onSubmitted={onSubmitted} />);

  const button = screen.getByRole("button", { name: "Run monitor" });

  fireEvent.click(button);
  expect(button).toHaveAttribute("aria-busy", "true");
  fireEvent.click(button);
  expect(fetchMock).toHaveBeenCalledTimes(1);
  expect(await screen.findByRole("alert")).toHaveTextContent("Connection lost");
  fireEvent.click(button);
  await screen.findByRole("alert");

  expect(fetchMock).toHaveBeenCalledTimes(2);
  expect(fetchMock.mock.calls[1]).toEqual(fetchMock.mock.calls[0]);
  expect(onSubmitted).not.toHaveBeenCalled();
});
