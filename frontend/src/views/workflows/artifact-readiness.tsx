import { AppLink } from "@monitor/app/router";
import type { ActionItem, Execution, ExecutionArtifact } from "@monitor/lib/dashboard-types";
import { WorkflowNotice } from "@monitor/views/workflows/workflow-notice";
import "@monitor/views/workflows/artifact-readiness.css";

type ArtifactReadinessProps = {
  actions: ActionItem[];
  artifacts: ExecutionArtifact[];
  execution: Pick<Execution, "id" | "status" | "error"> | undefined;
};

export const ArtifactReadiness = ({
  actions,
  artifacts,
  execution,
}: ArtifactReadinessProps): React.JSX.Element | null => {
  if (!artifacts.some((artifact) => artifact.kind === "patch") || !execution) return null;

  const approval = actions.find((item) => item.kind === "remediation-approval" && item.execution_id === execution.id);

  if (approval?.state === "pending") {
    return (
      <WorkflowNotice className="artifact-readiness artifact-readiness--ready" tone="warning">
        <strong>Ready for your approval</strong>
        <p>Validation passed and the exact change was staged. No pull request has been opened.</p>
        <AppLink href={`/?action=${encodeURIComponent(approval.id)}`}>Review and decide on the Dashboard</AppLink>
      </WorkflowNotice>
    );
  }

  if (execution.status === "failed") {
    const validationFailed = execution.error?.includes("snap build") || execution.error?.includes("validation");

    return (
      <WorkflowNotice className="artifact-readiness artifact-readiness--failed" tone="error">
        <strong>Patch is not ready for approval</strong>
        <p>
          {validationFailed
            ? "Snap validation failed, so this patch was retained as diagnostic output only. It was not staged and no pull-request approval was queued."
            : "The remediation stopped before an approval was queued. Review its failed steps before deciding whether to retry it."}
        </p>
      </WorkflowNotice>
    );
  }

  if (["queued", "running", "retrying"].includes(execution.status)) {
    return (
      <WorkflowNotice className="artifact-readiness" tone="information">
        <strong>Remediation is still in progress</strong>
        <p>The patch cannot be approved until validation and staging finish.</p>
      </WorkflowNotice>
    );
  }

  return null;
};
