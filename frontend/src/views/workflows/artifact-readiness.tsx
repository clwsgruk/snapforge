import { AppLink } from "@monitor/app/router";
import type { ActionItem, Execution, ExecutionArtifact } from "@monitor/lib/dashboard-types";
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
      <div className="artifact-readiness artifact-readiness--ready">
        <strong>Ready for your approval</strong>
        <p>Validation passed and the exact change was staged. No pull request has been opened.</p>
        <AppLink href={`/?action=${encodeURIComponent(approval.id)}`}>Review and decide on the Dashboard</AppLink>
      </div>
    );
  }

  if (execution.status === "failed") {
    const validationFailed = execution.error?.includes("snap build") || execution.error?.includes("validation");

    return (
      <div className="artifact-readiness artifact-readiness--failed">
        <strong>Patch is not ready for approval</strong>
        <p>
          {validationFailed
            ? "Snap validation failed, so this patch was retained as diagnostic output only. It was not staged and no pull-request approval was queued."
            : "The remediation stopped before an approval was queued. Review its failed steps before deciding whether to retry it."}
        </p>
      </div>
    );
  }

  if (["queued", "running", "retrying"].includes(execution.status)) {
    return (
      <div className="artifact-readiness">
        <strong>Remediation is still in progress</strong>
        <p>The patch cannot be approved until validation and staging finish.</p>
      </div>
    );
  }

  return null;
};
