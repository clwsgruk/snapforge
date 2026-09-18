import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";

import type { ConfigurationSnapshot } from "@monitor/lib/dashboard-types";
import { getConfiguration, updateConfiguration } from "@monitor/views/configuration/configuration-actions";
import ConfigurationPage from "@monitor/views/configuration/configuration-page";

vi.mock("@monitor/views/configuration/configuration-actions", () => ({
  getConfiguration: vi.fn<typeof getConfiguration>(),
  updateConfiguration: vi.fn<typeof updateConfiguration>(),
}));

const snapshot: ConfigurationSnapshot = {
  revision: 3,
  csrf_token: "request-token",
  settings: [
    {
      key: "notification-user",
      section: "harness",
      label: "Notification user",
      description: "Notification recipient.",
      type: "string",
      baseline: "owner",
      effective: "bot",
      override: "bot",
      editable: true,
    },
    {
      key: "write-actions",
      section: "harness",
      label: "Write actions",
      description: "External writes.",
      type: "boolean",
      baseline: false,
      effective: false,
      editable: true,
    },
    {
      key: "runner-root",
      section: "harness",
      label: "Runner root",
      description: "Deployment-managed path.",
      type: "string",
      baseline: "/runner",
      effective: "/runner",
      editable: false,
    },
  ],
};

beforeEach(() => {
  vi.mocked(getConfiguration).mockResolvedValue(snapshot);
  vi.mocked(updateConfiguration).mockResolvedValue({ ...snapshot, revision: 4 });
});
afterEach(() => {
  cleanup();
  vi.resetAllMocks();
});

const openEditor = async (): Promise<void> => {
  fireEvent.click(await screen.findByRole("button", { name: "Edit Notification user" }));
};

test("shows defaults and locked values, edits on demand and cancels locally", async () => {
  render(<ConfigurationPage dashboard={null} pathname="/configuration/harness" onChanged={() => {}} />);
  await openEditor();
  expect(screen.getByText("owner")).toBeVisible();
  expect(screen.getByText("Locked · /runner")).toBeVisible();
  expect(screen.queryByRole("button", { name: "Edit Runner root" })).not.toBeInTheDocument();

  const input = screen.getByRole("textbox", { name: "Notification user override" });

  expect(input).toHaveValue("bot");
  fireEvent.change(input, { target: { value: "new-bot" } });
  expect(screen.getByText("1 unsaved change")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(screen.queryByRole("textbox")).not.toBeInTheDocument();
  expect(screen.queryByText("1 unsaved change")).not.toBeInTheDocument();
  expect(updateConfiguration).not.toHaveBeenCalled();
});

test("does not mark a restored original value dirty", async () => {
  render(<ConfigurationPage dashboard={null} pathname="/configuration/harness" onChanged={() => {}} />);
  await openEditor();

  const input = screen.getByRole("textbox", { name: "Notification user override" });

  fireEvent.change(input, { target: { value: "new-bot" } });
  fireEvent.change(input, { target: { value: "bot" } });
  expect(screen.queryByRole("button", { name: "Save changes" })).not.toBeInTheDocument();
});

test("resets an override to its deployment default with a revisioned save", async () => {
  const onChanged = vi.fn<() => void>();

  render(<ConfigurationPage dashboard={null} pathname="/configuration/harness" onChanged={onChanged} />);
  await openEditor();
  fireEvent.click(screen.getByRole("button", { name: "Use default for Notification user" }));
  fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
  await waitFor(() => expect(onChanged).toHaveBeenCalledOnce());
  expect(updateConfiguration).toHaveBeenCalledWith(3, { "notification-user": null }, "request-token", false);
  expect(screen.queryByText("1 unsaved change")).not.toBeInTheDocument();
});

test("preserves a rejected draft and allows retry", async () => {
  vi.mocked(updateConfiguration).mockRejectedValueOnce(new Error("Configuration changed; reload before saving."));
  render(<ConfigurationPage dashboard={null} pathname="/configuration/harness" onChanged={() => {}} />);
  await openEditor();
  fireEvent.change(screen.getByRole("textbox"), { target: { value: "new-bot" } });
  fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("Configuration changed");
  expect(screen.getByRole("textbox")).toHaveValue("new-bot");
  expect(screen.getByRole("button", { name: "Save changes" })).toBeEnabled();
});

test("shows a recovery failure and disables editing on load", async () => {
  vi.mocked(getConfiguration).mockResolvedValue({ ...snapshot, recovery_error: "Runtime rollback failed." });
  render(<ConfigurationPage dashboard={null} pathname="/configuration/harness" onChanged={() => {}} />);
  expect(await screen.findByRole("alert")).toHaveTextContent("Configuration requires recovery");
  expect(screen.getByRole("button", { name: "Edit Notification user" })).toBeDisabled();
  expect(screen.getByRole("button", { name: "Edit Write actions" })).toBeDisabled();
});

test("refreshes recovery state after a failed apply without losing the draft", async () => {
  vi.mocked(getConfiguration)
    .mockResolvedValueOnce(snapshot)
    .mockResolvedValue({ ...snapshot, recovery_error: "Runtime rollback failed." });
  vi.mocked(updateConfiguration).mockRejectedValue(new Error("Configuration apply failed."));
  render(<ConfigurationPage dashboard={null} pathname="/configuration/harness" onChanged={() => {}} />);
  await openEditor();
  fireEvent.change(screen.getByRole("textbox"), { target: { value: "new-bot" } });
  fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
  expect(await screen.findByText("Configuration requires recovery")).toBeInTheDocument();
  expect(screen.getByRole("textbox")).toHaveValue("new-bot");
  expect(screen.getByRole("textbox")).toBeDisabled();
  expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();
  expect(screen.getByRole("button", { name: "Use default for Notification user" })).toBeDisabled();
  fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
  expect(updateConfiguration).toHaveBeenCalledOnce();
});

test("requires explicit confirmation before enabling external writes", async () => {
  render(<ConfigurationPage dashboard={null} pathname="/configuration/harness" onChanged={() => {}} />);
  fireEvent.click(await screen.findByRole("button", { name: "Edit Write actions" }));
  fireEvent.change(screen.getByRole("combobox", { name: "Write actions override" }), { target: { value: "true" } });

  const save = screen.getByRole("button", { name: "Save changes" });

  expect(save).toBeDisabled();
  fireEvent.click(screen.getByRole("checkbox", { name: "I understand this enables external GitHub changes" }));
  fireEvent.click(save);
  await waitFor(() =>
    expect(updateConfiguration).toHaveBeenCalledWith(3, { "write-actions": true }, "request-token", true),
  );
});

test("edits agent resource strings and converts timeout seconds to nanoseconds", async () => {
  vi.mocked(getConfiguration).mockResolvedValue({
    revision: 3,
    csrf_token: "request-token",
    settings: [
      {
        key: "agent-profile-1-model",
        section: "agent",
        label: "Model",
        description: "Future model.",
        type: "string",
        baseline: "original",
        effective: "original",
        editable: true,
      },
      {
        key: "agent-profile-1-cpus",
        section: "agent",
        label: "CPUs",
        description: "CPU limit.",
        type: "string",
        baseline: "4",
        effective: "4",
        editable: true,
      },
      {
        key: "agent-profile-1-memory",
        section: "agent",
        label: "Memory",
        description: "Memory limit.",
        type: "string",
        baseline: "8g",
        effective: "8g",
        editable: true,
      },
      {
        key: "agent-profile-1-timeout",
        section: "agent",
        label: "Timeout",
        description: "Runtime limit.",
        type: "duration",
        baseline: 3600000000000,
        effective: 3600000000000,
        editable: true,
      },
    ],
  });
  render(<ConfigurationPage dashboard={null} pathname="/configuration/agent" onChanged={() => {}} />);

  for (const [label, value] of [
    ["Model", "new-model"],
    ["CPUs", "0.5"],
    ["Memory", "512m"],
    ["Timeout", "120"],
  ]) {
    fireEvent.click(await screen.findByRole("button", { name: `Edit ${label}` }));
    fireEvent.change(screen.getByLabelText(`${label} override`), { target: { value } });
  }

  fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
  await waitFor(() =>
    expect(updateConfiguration).toHaveBeenCalledWith(
      3,
      {
        "agent-profile-1-model": "new-model",
        "agent-profile-1-cpus": "0.5",
        "agent-profile-1-memory": "512m",
        "agent-profile-1-timeout": 120000000000,
      },
      "request-token",
      false,
    ),
  );
});
