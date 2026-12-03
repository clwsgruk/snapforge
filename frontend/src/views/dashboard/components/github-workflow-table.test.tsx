import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";

import { emptyDashboard } from "@monitor/test-dashboard";
import { GitHubWorkflowTable } from "@monitor/views/dashboard/components/github-workflow-table";

const url = "https://github.com/snapcrafters/example/actions/runs/1/attempts/1";

afterEach(cleanup);
test.each([
  ["unknown", "SSLEOFError; example.cc:1:1: error: compile failed", "Conflicting failure evidence requires review."],
  ["unknown", "file 'example.snap' does not exist", "Missing output alone cannot identify the cause."],
  ["blocked", "Base 'core22' is not supported", "Operator configuration needs attention."],
] as const)(
  "preserves the backend %s classification instead of rematching evidence",
  (disposition, evidence, summary) => {
    render(
      <GitHubWorkflowTable
        variant="failed"
        runs={[{ id: 1, repo: "snapcrafters/example", name: "Build", role: "update", html_url: url }]}
        dashboard={{
          ...emptyDashboard,
          findings: [
            {
              id: "finding",
              repository: "snapcrafters/example",
              kind: "failed-run",
              status: "open",
              summary: "Build failed",
              source_url: url,
              first_seen_at: "",
              last_seen_at: "",
            },
          ],
          classification_history: [
            {
              id: "classification",
              finding_id: "finding",
              repository: "snapcrafters/example",
              revision: 1,
              classifier_id: "job-consensus",
              disposition,
              confidence: 0.4,
              summary,
              evidence: [evidence],
              authoritative: false,
              created_at: "",
            },
          ],
        }}
      />,
    );
    expect(screen.getByText(disposition === "unknown" ? `Build failed. ${summary}` : summary)).toBeInTheDocument();
    expect(screen.queryByText("Snapcraft lost its connection to a remote service.")).not.toBeInTheDocument();
  },
);
