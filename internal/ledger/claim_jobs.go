package ledger

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

const (
	maxOwnedChecks = 100
	maxJobPages    = 5
)

// claimReader reads Actions metadata for protected recovery.
type claimReader interface {
	Get(context.Context, string, any) error
}

type claimInspection struct {
	Events                              []operation.Envelope
	Outstanding, Awaiting, LookupIssues int
}

// inspectClaims checks a bounded collection from a verified snapshot. Active
// or ambiguous owning attempts cannot produce terminal fallbacks.
func inspectClaims(ctx context.Context, github claimReader, dashboard databranch.Dashboard, recorder operation.Run) (claimInspection, error) {
	result := claimInspection{}
	claims := slices.Clone(dashboard.Operations)
	slices.SortFunc(claims, func(a, b databranch.Operation) int {
		if order := a.CreatedAt.Compare(b.CreatedAt); order != 0 {
			return order
		}

		return strings.Compare(a.ID, b.ID)
	})

	byOwner := make(map[operation.ClaimOwner]ownedAttempt)

	var checked int

	for _, claim := range claims {
		phase := claimPhase(claim)
		if phase == "" || claim.Owner == nil || claim.Owner.Run.Repository != recorder.Repository {
			continue
		}

		result.Outstanding++
		if checked >= maxOwnedChecks || len(result.Events) >= databranch.MaxRecoveryEvents {
			continue
		}

		checked++

		attempt, found := byOwner[*claim.Owner]
		if !found {
			var err error

			attempt, err = inspectOwnedAttempt(ctx, github, *claim.Owner)
			if err != nil {
				if ctx.Err() != nil {
					return claimInspection{}, ctx.Err()
				}

				result.LookupIssues++
			}

			byOwner[*claim.Owner] = attempt
		}

		event, err := attempt.recover(claim, recorder, phase)
		if err != nil {
			return claimInspection{}, err
		}

		if event.EventID != "" {
			result.Events = append(result.Events, event)
		}
	}

	result.Awaiting = result.Outstanding - len(result.Events)

	return result, nil
}

func claimPhase(claim databranch.Operation) string {
	if claim.Kind == operation.KindRepair && claim.Outcome == operation.OutcomeValidated {
		for _, phase := range claim.Phases {
			if phase.Step == "staging" {
				return ""
			}
		}

		return operation.RecoveryStage
	}

	if claim.Status != operation.StatusPending && claim.Status != operation.StatusRunning {
		return ""
	}

	switch claim.Kind {
	case operation.KindApply:
		return operation.RecoveryEffect
	case operation.KindRepair:
		return operation.RecoveryRepair
	case operation.KindClassify:
		return operation.RecoveryClassify
	default:
		return ""
	}
}

type ownedAttempt struct {
	run       operation.Run
	updatedAt time.Time
	jobs      []actionsJob
}

type actionsJob struct {
	ID          int64     `json:"id"`
	RunID       int64     `json:"run_id"`
	Attempt     int       `json:"run_attempt"`
	Name        string    `json:"name"`
	Status      string    `json:"status"`
	Conclusion  string    `json:"conclusion"`
	StartedAt   time.Time `json:"started_at"`
	CompletedAt time.Time `json:"completed_at"`
	Steps       []struct {
		Name       string `json:"name"`
		Conclusion string `json:"conclusion"`
	} `json:"steps"`
}

func inspectOwnedAttempt(ctx context.Context, github claimReader, owner operation.ClaimOwner) (ownedAttempt, error) {
	if owner.Validate() != nil {
		return ownedAttempt{}, ErrBindingConflict
	}

	var latest actionsRunResponse

	endpoint := fmt.Sprintf("repos/%s/actions/runs/%d", owner.Run.Repository, owner.Run.ID)
	if err := github.Get(ctx, endpoint, &latest); err != nil {
		return ownedAttempt{}, err
	}

	if !matchesOwner(latest, owner) {
		return ownedAttempt{}, ErrBindingConflict
	}

	if latest.Status != "completed" || latest.Conclusion == "" {
		return ownedAttempt{}, nil
	}

	jobs, err := ownedJobs(ctx, github, endpoint, latest)
	if err != nil {
		return ownedAttempt{}, err
	}

	var checked actionsRunResponse

	if err := github.Get(ctx, endpoint, &checked); err != nil {
		return ownedAttempt{}, err
	}

	if !matchesOwner(checked, owner) || checked.RunAttempt != latest.RunAttempt || checked.Status != "completed" ||
		checked.Conclusion != latest.Conclusion || checked.HeadSHA != latest.HeadSHA {
		return ownedAttempt{}, nil
	}

	run := owner.Run
	run.Attempt, run.JobID = checked.RunAttempt, 0

	return ownedAttempt{run: run, updatedAt: checked.UpdatedAt, jobs: jobs}, nil
}

func matchesOwner(run actionsRunResponse, owner operation.ClaimOwner) bool {
	return run.ID == owner.Run.ID && run.RunAttempt >= owner.Run.Attempt && run.HeadRepository.FullName == owner.Run.Repository &&
		"refs/heads/"+run.HeadBranch == owner.Ref && run.Path == ".github/workflows/"+owner.Run.Workflow && validCommitSHA(run.HeadSHA)
}

func ownedJobs(ctx context.Context, github claimReader, endpoint string, latest actionsRunResponse) ([]actionsJob, error) {
	var jobs []actionsJob

	seen := make(map[int64]bool)

	var total int

	for page := 1; page <= maxJobPages; page++ {
		var response struct {
			Jobs  []actionsJob `json:"jobs"`
			Total *int         `json:"total_count"`
		}

		path := fmt.Sprintf("%s/attempts/%d/jobs?per_page=100&page=%d", endpoint, latest.RunAttempt, page)
		if err := github.Get(ctx, path, &response); err != nil {
			return nil, err
		}

		if response.Total == nil || len(response.Jobs) > 100 || response.Jobs == nil || (page > 1 && *response.Total != total) {
			return nil, ErrArtifactBinding
		}

		total = *response.Total

		for _, job := range response.Jobs {
			if job.ID <= 0 || seen[job.ID] || job.RunID != latest.ID || (job.Attempt != 0 && job.Attempt != latest.RunAttempt) {
				return nil, ErrArtifactBinding
			}

			seen[job.ID] = true
		}

		jobs = append(jobs, response.Jobs...)
		if len(jobs) == total {
			return jobs, nil
		}

		if len(jobs) > total || len(response.Jobs) < 100 {
			break
		}
	}

	return nil, ErrArtifactBinding
}

func (a ownedAttempt) recover(claim databranch.Operation, recorder operation.Run, phase string) (operation.Envelope, error) {
	if a.run.ID == 0 || a.updatedAt.IsZero() {
		return operation.Envelope{}, nil
	}

	leaf := phase + " [" + claim.ID + "]"

	var matching []actionsJob

	for _, job := range a.jobs {
		parts := strings.Split(job.Name, " / ")
		if strings.EqualFold(parts[len(parts)-1], leaf) {
			matching = append(matching, job)
		}
	}

	if len(matching) > 1 {
		return operation.Envelope{}, nil
	}

	run := a.run
	outcome, detail, occurredAt := operation.OutcomeUnknown, "latest owning attempt finished without the expected job", a.updatedAt

	if len(matching) == 1 {
		job := matching[0]
		if job.Status != "completed" || job.Conclusion == "" {
			return operation.Envelope{}, nil
		}

		run.JobID = job.ID

		outcome, detail = recoveredJob(job, phase)
		if !job.CompletedAt.IsZero() {
			occurredAt = job.CompletedAt
		}
	}

	iteration := 0
	if claim.Budget != nil {
		iteration = claim.Budget.UsedIterations
	}

	return operation.RecoverClaim(operation.Expected{
		OperationID: claim.ID, Kind: claim.Kind, Run: run, RecordedBy: &recorder,
		RepairIteration: iteration, Subject: claim.Subject, Lineage: claim.Lineage,
		RequestID: claim.RequestID, OccurredAt: occurredAt,
	}, outcome, phase, detail)
}

func recoveredJob(job actionsJob, phase string) (operation.Outcome, string) {
	if job.Conclusion == "skipped" || job.StartedAt.IsZero() {
		return operation.OutcomeUnknown, "expected job did not start in the latest attempt"
	}

	for _, step := range job.Steps {
		if strings.HasPrefix(step.Name, "Upload ") && step.Conclusion == "success" {
			return operation.OutcomeUnknown, "job uploaded a result but publication is unconfirmed"
		}
	}

	if phase == operation.RecoveryEffect || phase == operation.RecoveryStage {
		return operation.OutcomeUnknown, "target effect may have occurred but no receipt was published"
	}

	return operation.RecoveryOutcome(job.Conclusion), "worker job finished without a retained result"
}
