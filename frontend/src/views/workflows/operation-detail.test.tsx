import { readFileSync } from "node:fs";

import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { afterEach, expect, test, vi } from "vitest";

import type { PublicEvidence, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { OperationDetailView } from "@monitor/views/workflows/operation-detail";

const fixture: { operations: SnapshotOperation[] } = JSON.parse(
  readFileSync(`${process.cwd()}/../fixtures/snapshot/dashboard.json`, "utf8"),
);

const operations = fixture.operations;

const operation = (id: string): SnapshotOperation => {
  const found = operations.find((candidate) => candidate.id === id);

  if (!found) throw new Error(`Missing fixture operation ${id}`);

  return found;
};

const operationHref = (id: string, expanded: boolean): string =>
  expanded ? `/workflows/operations/${id}?view=failed` : `/workflows?view=failed&operation=${id}`;

const renderOperation = (selected: SnapshotOperation): void => {
  render(
    <OperationDetailView
      expanded={false}
      operation={selected}
      operationHref={operationHref}
      operations={operations}
      selectedID={selected.id}
      onClose={() => {}}
    />,
  );
};

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

test("shows exhausted validation, retry lineage, per-attempt jobs and evidence from the fixture", () => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date("2026-11-30T12:05:00Z"));

  const exhausted = operation("op-repair-audacity-2");

  renderOperation(exhausted);

  expect(screen.getByRole("heading", { name: "Repair operation" })).toBeInTheDocument();
  expect(screen.getAllByText("Validation failed · 3 of 3 attempts", { exact: true }).length).toBeGreaterThan(0);
  expect(screen.getByText("Operator retry allowed", { exact: true })).toBeInTheDocument();
  expect(screen.getAllByText(/Failed validator:/).length).toBeGreaterThan(0);
  expect(screen.getAllByText("snapcraft-native-lxd", { exact: true }).length).toBeGreaterThan(0);

  fireEvent.click(screen.getByRole("tab", { name: "Record" }));

  const previous = screen.getByRole("link", { name: "Repair · Time budget exhausted · 2 of 3 attempts" });

  expect(previous).toHaveAttribute("href", "/workflows?view=failed&operation=op-repair-audacity-1");
  expect(screen.getByText("Retries op-repair-audacity-1 · op-repair-audacity-2")).toBeInTheDocument();

  fireEvent.click(screen.getByRole("tab", { name: "Overview" }));

  const latestEvidence = screen
    .getAllByRole("link", { name: /Download artifact \(GitHub sign-in required\)/ })
    .find((link) => link.getAttribute("href")?.includes("99007"));

  expect(latestEvidence).toHaveAttribute(
    "href",
    "https://github.com/clwsgruk/snapforge/actions/runs/17004/artifacts/99007",
  );
  expect(screen.getAllByText(/Run 17004 · attempt 1 · expires/).length).toBeGreaterThan(0);
  expect(
    screen.getByText("sha256:dab7a660840dce6fb31ff4283a9c2f4576f0f3ada325fdf2e4a4d4fa81342132"),
  ).toBeInTheDocument();

  const jobLinks = screen.getAllByRole("link", { name: /job log/ });

  expect(jobLinks.some((link) => link.getAttribute("href")?.endsWith("/17004/job/88301"))).toBe(true);
  expect(jobLinks.some((link) => link.getAttribute("href")?.endsWith("/17004/job/88302"))).toBe(true);
  expect(screen.getAllByRole("link", { name: /Run #17004 · attempt 1/ })[0]).toHaveAttribute(
    "href",
    "https://github.com/clwsgruk/snapforge/actions/runs/17004/attempts/1",
  );

  fireEvent.click(screen.getByText("Attempt 1", { exact: true }));
  expect(screen.getByText("Stage package not found: libportaudio2")).toBeInTheDocument();
  expect(
    screen
      .getAllByRole("link", { name: /Download artifact \(GitHub sign-in required\)/ })
      .some((link) => link.getAttribute("href")?.includes("99002")),
  ).toBe(true);
});

test("shows why an already-fixed repair ended without offering a retry", () => {
  const reason = "The checked-out commit already contains the polkit fix.";

  renderOperation({
    id: "op-repair-already-fixed",
    kind: "repair",
    status: "skipped",
    outcome: "no-change",
    reason,
    label: "",
    operator_retry_allowed: false,
    created_at: "2026-12-07T17:57:00Z",
    updated_at: "2026-12-07T18:04:00Z",
    phases: [],
  });

  expect(screen.getAllByText("No change needed").length).toBeGreaterThan(0);
  expect(screen.getByText(reason)).toBeInTheDocument();
  expect(screen.queryByText("Operator retry allowed")).toBeNull();
});

test("shows validated attempt phases and effect receipts", () => {
  renderOperation(operation("op-repair-obs-1"));

  expect(screen.getByText("Validated · 1 of 3 attempts", { exact: true })).toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "GitHub Actions" })).toBeInTheDocument();
  expect(screen.getAllByRole("link", { name: /job log/ })[0]).toHaveAttribute(
    "href",
    "https://github.com/clwsgruk/snapforge/actions/runs/17010/job/88501",
  );
  expect(screen.getByRole("heading", { name: "Receipts" })).toBeInTheDocument();
  expect(screen.getByRole("link", { name: /Open recorded effect/ })).toHaveAttribute(
    "href",
    "https://github.com/clwsgruk/obs-studio/tree/snapforge/proposal-obs-1",
  );
});

test.each([
  {
    id: "op-unknown",
    status: "unknown",
    outcome: "outcome-unknown",
    expectedLabel: "Outcome unknown",
    reason: "The sweep found no recoverable result envelope.",
  },
  {
    id: "op-reconciliation",
    status: "running",
    outcome: undefined,
    expectedLabel: "Running",
    reason: "Publication is overdue; awaiting reconciliation.",
  },
])("renders $expectedLabel with its Actions run link", ({ id, status, outcome, expectedLabel, reason }) => {
  const selected: SnapshotOperation = {
    id,
    kind: "repair",
    status,
    outcome,
    label: "",
    reason,
    created_at: "2026-11-30T12:00:00Z",
    updated_at: "2026-11-30T12:05:00Z",
    operator_retry_allowed: false,
    phases: [
      {
        name: "repair",
        job: "repair",
        status: "in_progress",
        run: { repository: "clwsgruk/snapforge", workflow: "repair.yml", run_id: 17099, run_attempt: 2, job_id: 89999 },
      },
    ],
  };

  renderOperation(selected);

  expect(screen.getAllByText(expectedLabel, { exact: true }).length).toBeGreaterThan(0);
  expect(screen.getByText(reason, { exact: true })).toBeInTheDocument();
  expect(screen.getByRole("link", { name: /Run #17099 · attempt 2/ })).toHaveAttribute(
    "href",
    "https://github.com/clwsgruk/snapforge/actions/runs/17099/attempts/2",
  );
});

test("links the latest Actions run attempt and uses an expanded h2", () => {
  const base = operation("op-repair-audacity-2");
  const first = base.phases.at(0);

  if (!first) throw new Error("Missing repair phase");

  const selected = {
    ...base,
    phases: [
      first,
      {
        ...first,
        started_at: "2026-11-30T00:00:00Z",
        completed_at: "2026-11-30T00:01:00Z",
        run: { ...first.run, run_attempt: 2 },
      },
    ],
  };

  render(
    <OperationDetailView
      expanded
      operation={selected}
      operationHref={operationHref}
      operations={operations}
      selectedID={selected.id}
      onClose={() => {}}
    />,
  );

  expect(screen.getByRole("heading", { name: "Repair operation", level: 2 })).toBeInTheDocument();
  expect(screen.getByRole("link", { name: /Run #17004 · attempt 2/ })).toHaveAttribute(
    "href",
    "https://github.com/clwsgruk/snapforge/actions/runs/17004/attempts/2",
  );
});

test("distinguishes expired evidence from evidence that was not published", async () => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date("2026-11-30T12:05:00Z"));

  const base = operation("op-repair-audacity-2");
  const source = base.evidence?.[0];

  if (!source) throw new Error("Missing operation evidence");

  const selected = {
    ...base,
    attempts: [],
    evidence: [
      { ...source, name: "expiring-evidence", expires_at: "2026-11-30T12:05:01Z", redacted: true },
      { ...source, name: "unredacted-evidence", expires_at: "2027-01-01T00:00:00Z", redacted: false },
    ],
  };

  renderOperation(selected);

  expect(screen.getByRole("link", { name: /Download artifact/ })).toBeInTheDocument();
  await act(() => vi.advanceTimersByTimeAsync(1000));
  expect(screen.getByText("Expired", { exact: true })).toBeInTheDocument();
  expect(screen.getByText("Not published", { exact: true })).toBeInTheDocument();
  expect(screen.queryByRole("link", { name: /Download artifact/ })).not.toBeInTheDocument();
});

test("shows the recorded effect as unavailable when its URL belongs to another repository", () => {
  const base = operation("op-repair-obs-1");
  const receipt = base.receipts?.[0];

  if (!receipt) throw new Error("Missing receipt fixture");

  renderOperation({ ...base, receipts: [{ ...receipt, url: "https://github.com/other/repository/x" }] });
  expect(screen.queryByRole("link", { name: /Open recorded effect/ })).not.toBeInTheDocument();
  expect(screen.getByText(/Open recorded effect/)).toHaveTextContent("(unavailable)");
});

const DetailJourney = (): React.JSX.Element => {
  const [open, setOpen] = useState(false);

  return (
    <>
      <button onClick={() => setOpen(true)}>Inspect operation</button>
      {open && (
        <OperationDetailView
          expanded={false}
          operation={undefined}
          operationHref={operationHref}
          operations={[]}
          selectedID="missing"
          onClose={() => setOpen(false)}
        />
      )}
    </>
  );
};

test("focuses the fly-out, reports a missing operation and restores its opener", () => {
  render(<DetailJourney />);

  const opener = screen.getByRole("button", { name: "Inspect operation" });

  opener.focus();
  fireEvent.click(opener);
  expect(screen.getByRole("heading", { name: "Operation details" })).toHaveFocus();
  expect(screen.getByRole("dialog")).toHaveAttribute("aria-modal", "true");
  expect(screen.getByRole("alert")).toHaveTextContent("Operation missing is not present in this snapshot.");
  expect(screen.getByRole("link", { name: "Open full screen" })).toHaveAttribute(
    "href",
    "/workflows/operations/missing?view=failed",
  );
  fireEvent.click(screen.getByRole("button", { name: "Close operation details" }));
  expect(opener).toHaveFocus();
});

test("files follow their recorded attempt and unmatched logs stay available once", async () => {
  const fetchLog = vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response("Validator output"));

  const file = (iteration: number, name: string): PublicEvidence => ({
    event_id: "event",
    member: name,
    ref: { iteration, kind: "log", name, size: 10, digest: name },
  });

  const selected: SnapshotOperation = {
    ...operation("op-repair-obs-1"),
    attempts: [
      { iteration: 2, status: "validated", validations: [{ name: "snapcraft", status: "passed" }] },
      { iteration: 1, status: "rejected", validations: [{ name: "desktop-entry", status: "failed" }] },
    ],
    public_evidence: [
      file(1, "round-1-validator-01.log"),
      file(2, "validator-01-command-02.log"),
      file(2, "round-1-validator-02.log"),
      file(0, "run.log"),
    ],
  };

  render(
    <OperationDetailView
      expanded={false}
      operation={selected}
      operations={[selected]}
      selectedID={selected.id}
      revision="revision"
      operationHref={operationHref}
      onClose={() => {}}
    />,
  );

  const latest = screen.getByRole("region", { name: "Files for attempt 2" });

  expect(latest).toBeVisible();
  expect(latest).toHaveTextContent("round-1-validator-02.log");
  expect(fetchLog).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText("snapcraft"));
  expect(await screen.findByTitle("validator-01-command-02.log")).toHaveTextContent("Command 2");
  fireEvent.click(screen.getByText("Attempt 1", { exact: true }));
  fireEvent.click(screen.getByText("desktop-entry"));
  expect(await screen.findByTitle("round-1-validator-01.log")).toHaveTextContent("Summary");
  expect(screen.getByRole("region", { name: "Repair patches and logs" })).toHaveTextContent("run.log");
  expect(screen.getAllByTitle(/\.log$/)).toHaveLength(4);
  expect(fetchLog).toHaveBeenCalledTimes(2);
});
