import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import type { ExecutionArtifact } from "@monitor/lib/dashboard-types";
import { ArtifactResult } from "@monitor/views/workflows/artifact-result";

const artifact: ExecutionArtifact = {
  id: "digest",
  kind: "patch",
  label: "Patch",
  size: 80,
  created_at: "2026-09-04T09:00:00Z",
  url: "/api/v1/executions/run/artifacts/digest",
};

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

test("loads and highlights a patch only when its disclosure opens", async () => {
  const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(
    new Response("@@ -1 +1 @@\n-old\n+new\n", {
      status: 206,
      headers: { "Content-Range": "bytes 0-24/80" },
    }),
  );

  const { container } = render(<ArtifactResult artifact={artifact} size="80 B" />);

  expect(fetchMock).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText("Patch"));
  await waitFor(() => expect(container.querySelector(".diff-line--addition")).toHaveTextContent("+new"));
  expect(container.querySelector(".diff-line--deletion")).toHaveTextContent("-old");
  expect(screen.getByRole("link", { name: "Open standalone" })).toHaveAttribute("href", artifact.url);
  expect(fetchMock).toHaveBeenCalledWith(
    artifact.url,
    expect.objectContaining({ headers: expect.objectContaining({ Range: "bytes=0-262143" }) }),
  );
});

test("offers ergonomic artifact controls in the expanded workspace", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response("-old\n+new\n", { status: 200 }));

  const { container } = render(<ArtifactResult artifact={artifact} size="80 B" workspace />);

  expect(screen.getByRole("button", { name: "Copy" })).toBeDisabled();
  fireEvent.click(screen.getByText("Patch"));
  await waitFor(() => expect(screen.getByRole("button", { name: "Copy" })).toBeEnabled());
  expect(screen.getByRole("link", { name: "Download" })).toHaveAttribute("download", "proposed-change.diff");

  const wrap = screen.getByRole("button", { name: "Wrap lines" });

  expect(wrap).toHaveAttribute("aria-pressed", "true");
  fireEvent.click(wrap);
  expect(wrap).toHaveAttribute("aria-pressed", "false");
  expect(container.querySelector(".artifact-preview__text")).toHaveClass("artifact-preview__text--unwrapped");
});
