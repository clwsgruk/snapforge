import { StatusIndicator } from "@monitor/components/status-indicator";
import "@monitor/views/workflows/agent-summaries.css";
import type { Execution, ExecutionArtifact } from "@monitor/lib/dashboard-types";
import { WorkflowNotice } from "@monitor/views/workflows/workflow-notice";

type AgentDisposition = { criticality: "success" | "warning" | "error" | "information"; label: string };

const agentDisposition = (
  artifact: ExecutionArtifact,
  hasPatch: boolean,
  status: Execution["status"] | undefined,
): AgentDisposition => {
  if (hasPatch && status === "failed") return { criticality: "error", label: "Not ready" };

  if (hasPatch && status && ["queued", "running", "retrying"].includes(status))
    return { criticality: "information", label: "In progress" };

  switch (artifact.disposition) {
    case "change-proposed":
      return { criticality: "warning", label: "Review change" };
    case "needs-triage":
      return { criticality: "error", label: "Needs triage" };
    case "blocked":
      return { criticality: "warning", label: "Blocked" };
    case "no-change-required":
      return { criticality: "success", label: "No change needed" };
    default:
      return hasPatch
        ? { criticality: "warning", label: "Review change" }
        : { criticality: "success", label: "No change proposed" };
  }
};

export const AgentSummaries = ({
  artifacts,
  status,
}: {
  artifacts: ExecutionArtifact[];
  status?: Execution["status"];
}): React.JSX.Element => {
  const hasPatch = artifacts.some((artifact) => artifact.kind === "patch");

  return (
    <>
      {artifacts
        .filter((artifact) => artifact.kind === "agent-log" && artifact.summary)
        .map((artifact) => {
          const disposition = agentDisposition(artifact, hasPatch, status);

          return (
            <WorkflowNotice className="agent-summary" tone="information" key={`${artifact.id}-summary`}>
              <div className="agent-summary__heading">
                <strong>Agent result</strong>
                <StatusIndicator tone={disposition.criticality} label={disposition.label} />
              </div>
              <p>{artifact.summary}</p>
            </WorkflowNotice>
          );
        })}
    </>
  );
};
