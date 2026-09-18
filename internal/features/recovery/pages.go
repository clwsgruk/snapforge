package recovery

import (
	"context"
	"fmt"
	"regexp"
)

// PagesInput binds a state check to the observed run and the deployment named in
// its diagnostics. Conflict identifies a different deployment blocking this one.
type PagesInput struct {
	Run          RerunInput `json:"run"`
	DeploymentID string     `json:"deployment_id"`
	Conflict     bool       `json:"conflict"`
}

// PagesResult is a read-only recovery decision: wait, retry, resolved, or review.
type PagesResult struct {
	Action  string `json:"action"`
	Status  string `json:"status"`
	Summary string `json:"summary"`
}

var deploymentIdentity = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

// CheckPages inspects exact deployment state without creating or cancelling a
// deployment. Unknown/API-error states require review, never speculative retries.
func (r *Rerunner) CheckPages(ctx context.Context, input PagesInput) (PagesResult, error) {
	review := PagesResult{Action: "review", Summary: "Pages deployment state is unavailable or ambiguous; inspect Pages before retrying. No source repair is justified."}
	if input.Run.Repository == "" || input.Run.RunID <= 0 || input.Run.RunAttempt <= 0 || input.Run.HeadSHA == "" || !deploymentIdentity.MatchString(input.DeploymentID) {
		return review, nil
	}

	var run struct {
		Attempt    int    `json:"run_attempt"`
		HeadSHA    string `json:"head_sha"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
	}

	getErr := r.github.Get(ctx, fmt.Sprintf("repos/%s/actions/runs/%d", input.Run.Repository, input.Run.RunID), &run)
	if getErr != nil {
		return review, fmt.Errorf("revalidate Pages run: %w", getErr)
	}

	if run.HeadSHA != input.Run.HeadSHA {
		return review, nil
	}

	if run.Attempt > input.Run.RunAttempt || run.Conclusion == "success" {
		return PagesResult{Action: "resolved", Summary: "The observed workflow has already advanced; no duplicate recovery is needed."}, nil
	}

	if run.Attempt != input.Run.RunAttempt || run.Status != "completed" || run.Conclusion != "failure" {
		return review, nil
	}

	var deployment struct {
		Status string `json:"status"`
	}

	getErr2 := r.github.Get(ctx, fmt.Sprintf("repos/%s/pages/deployments/%s", input.Run.Repository, input.DeploymentID), &deployment)
	if getErr2 != nil {
		return review, fmt.Errorf("read Pages deployment status: %w", getErr2)
	}

	review.Status = deployment.Status
	switch deployment.Status {
	case "succeed":
		if input.Conflict {
			return PagesResult{Action: "retry", Status: deployment.Status, Summary: "The blocking deployment completed; the original failed workflow may be retried."}, nil
		}

		return PagesResult{Action: "resolved", Status: deployment.Status, Summary: "The requested Pages deployment already succeeded; no rerun is needed."}, nil
	case "deployment_queued", "deployment_in_progress", "queued", "in_progress", "deployment_attempt_error":
		return PagesResult{Action: "wait", Status: deployment.Status, Summary: "Pages is still processing the deployment; wait without cancelling it."}, nil
	case "deployment_failed", "deployment_content_failed", "deployment_cancelled", "deployment_lost":
		if input.Conflict {
			return PagesResult{Action: "retry", Status: deployment.Status, Summary: "The different blocking deployment is terminal; retry the original failed workflow."}, nil
		}
		// Even deployment_failed can indicate invalid content. Its generic retry
		// message is not enough evidence for an authoritative service diagnosis.
		review.Summary = "Pages reported " + deployment.Status + "; inspect deployment/content diagnostics before requesting another run. No automatic patch or rerun is justified."
	}

	return review, nil
}
