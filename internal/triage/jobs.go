package triage

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/clwsgruk/snapforge/internal/observation"
)

var errInvalidRepository = errors.New("triage requires one repository")

// JobEvidence binds diagnostics to one immutable job, never a successful sibling.
type JobEvidence struct {
	CompletedAt        string       `json:"completed_at,omitempty"`
	ID                 string       `json:"id"`
	Name               string       `json:"name"`
	URL                string       `json:"url"`
	Conclusion         string       `json:"conclusion"`
	Lines              []string     `json:"lines"`
	Annotations        []string     `json:"annotations"`
	Complete           bool         `json:"complete"`
	EvidenceVersion    int          `json:"evidence_version,omitempty"`
	LineSources        []LineSource `json:"line_sources,omitempty"`
	OmittedDiagnostics bool         `json:"omitted_diagnostics,omitempty"`
}

// JobResult retains every diagnosis and the selected per-job decision. Matches
// keeps the historical "signals" JSON key for persisted assessments.
type JobResult struct {
	Job            JobEvidence `json:"job"`
	Selected       Signal      `json:"selected"`
	Matches        []Match     `json:"signals"`
	ExcludedReason string      `json:"excluded_reason,omitempty"`
}

// ClassifyJobs evaluates every participating job before considering an agent.
// Incomplete evidence, conflicting diagnoses, and known plus unknown jobs require
// review. Excluded matrix cancellations remain in the returned audit results.
func (s *Service) ClassifyJobs(ctx context.Context, input Input, jobs []JobEvidence, complete bool) (Signal, []JobResult, error) {
	if input.Finding.Repository == "" {
		return Signal{}, nil, errInvalidRepository
	}

	evaluation, err := s.evaluateJobs(ctx, input, jobs, complete)
	if err != nil {
		return Signal{}, evaluation.auditResults(), err
	}

	decision, err := s.classifyParticipatingJobs(ctx, input, evaluation.participating, evaluation.complete)

	return decision, evaluation.auditResults(), err
}

type jobEvaluation struct {
	participating []JobResult
	excluded      []JobResult
	complete      bool
}

func (e jobEvaluation) auditResults() []JobResult {
	return append(e.participating, e.excluded...)
}

func (s *Service) evaluateJobs(ctx context.Context, input Input, jobs []JobEvidence, complete bool) (jobEvaluation, error) {
	evaluation := jobEvaluation{complete: complete}

	for _, job := range jobs {
		if job.Conclusion == "success" || job.Conclusion == "skipped" {
			continue
		}

		if isDependentMatrixCancellation(job) {
			evaluation.excluded = append(evaluation.excluded, JobResult{
				Job:            job,
				ExcludedReason: "dependent-matrix-cancellation",
			})

			continue
		}

		selected, matches, err := s.classifyRules(ctx, jobInput(input, job))
		if err != nil {
			return evaluation, fmt.Errorf("classify job %s: %w", job.ID, err)
		}

		if !selected.Matched {
			selected = Signal{
				ClassifierID: "unclassified",
				Matched:      true,
				Disposition:  observation.Unknown,
			}
		}

		evaluation.complete = evaluation.complete && completeJobEvidence(job)
		evaluation.participating = append(evaluation.participating, JobResult{
			Job:      job,
			Selected: selected,
			Matches:  matches,
		})
	}

	return evaluation, nil
}

func completeJobEvidence(job JobEvidence) bool {
	if !job.Complete || job.ID == "" || job.OmittedDiagnostics {
		return false
	}

	return validSources(job.Lines, job.LineSources, job.EvidenceVersion)
}

// classifyParticipatingJobs checks run-level eligibility before asking agents.
// Agent decisions update results in place so the returned audit includes them.
func (s *Service) classifyParticipatingJobs(ctx context.Context, input Input, results []JobResult, complete bool) (Signal, error) {
	if len(results) == 0 || !complete {
		return aggregateReview(
			"incomplete-evidence",
			"Failed-job evidence is incomplete; inspect the exact attempt before requesting a rerun or repair.",
			results,
		), nil
	}

	knownJobs := 0

	for _, result := range results {
		if result.Selected.Authoritative {
			knownJobs++
		}

		if result.Selected.ReviewRequired {
			return aggregateReview("mixed-job-evidence", "Conflicting diagnostics require job-level review.", results), nil
		}
	}

	if knownJobs > 0 && knownJobs < len(results) {
		return aggregateReview(
			"mixed-job-evidence",
			"Some failed jobs have a known cause and others do not; review each job before choosing a run-level action.",
			results,
		), nil
	}

	if knownJobs == len(results) {
		return jobConsensus(results), nil
	}

	if s.agent == nil && len(results) > 1 && !slices.ContainsFunc(results, func(result JobResult) bool {
		return result.Job.Conclusion == "cancelled"
	}) {
		return aggregateReview("unclassified-jobs", "No failed job has a conclusive deterministic diagnosis.", results), nil
	}

	// Every participating job is inconclusive. Only now may an agent contribute;
	// cancellation still never asks an agent to invent a repair.
	for index := range results {
		job := &results[index]
		if job.Job.Conclusion == "cancelled" {
			continue
		}

		selected, matches, err := s.classifyAgent(ctx, jobInput(input, job.Job), job.Matches)
		if err != nil {
			return Signal{}, err
		}

		job.Selected = selected
		job.Matches = matches
	}

	return jobConsensus(results), nil
}

func jobConsensus(results []JobResult) Signal {
	first := results[0].Selected

	if len(results) == 1 {
		if first.Authoritative {
			return first
		}

		return aggregateReview(
			"unclassified-job",
			"The failed job does not have an authoritative recovery or repair decision; review this job.",
			results,
		)
	}

	for _, result := range results {
		selected := result.Selected

		agrees := selected.Disposition == first.Disposition && selected.Recovery == first.Recovery
		if !selected.Authoritative || !agrees {
			return aggregateReview(
				"mixed-job-evidence",
				"Failed jobs do not share an authoritative recovery or repair decision; review each job.",
				results,
			)
		}
	}

	aggregate := first
	aggregate.ClassifierID = "job-consensus"
	aggregate.Family = ""
	aggregate.Summary = "All failed jobs agree: " + string(first.Disposition) + "."
	aggregate.Evidence = nil
	aggregate.Validation = slices.Clone(first.Validation)
	aggregate.Constraints = slices.Clone(first.Constraints)

	for _, result := range results {
		aggregate.Evidence = append(aggregate.Evidence, jobSummary(result))
		aggregate.Evidence = append(aggregate.Evidence, result.Selected.Evidence...)
		aggregate.Validation = appendUnique(aggregate.Validation, result.Selected.Validation...)
		aggregate.Constraints = appendPolicies(aggregate.Constraints, result.Selected.Constraints...)
		aggregate.Confidence = min(aggregate.Confidence, result.Selected.Confidence)
	}

	slices.Sort(aggregate.Validation)

	return aggregate
}

func isDependentMatrixCancellation(job JobEvidence) bool {
	if job.Conclusion != "cancelled" || !completeJobEvidence(job) {
		return false
	}

	dependent := false

	for _, annotation := range job.Annotations {
		lower := strings.ToLower(strings.TrimSpace(annotation))
		if strings.HasPrefix(lower, "the strategy configuration was canceled because ") && strings.HasSuffix(lower, " failed") {
			dependent = true

			continue
		}

		if !matrixCancellationNotice(lower) {
			return false
		}
	}

	return dependent
}

// matrixCancellationNotice accepts only generic cancellation fallout and the
// hosted-runner migration notice. Independent failures still participate.
func matrixCancellationNotice(annotation string) bool {
	if annotation == "the operation was canceled." || annotation == "the operation was cancelled." ||
		annotation == "process completed with exit code 1." {
		return true
	}

	annotation = strings.Trim(annotation, "\"")

	return strings.HasPrefix(annotation, "the ubuntu-latest label will migrate to ubuntu ") &&
		strings.Contains(annotation, ". for more information, see https://github.com/actions/runner-images/issues/")
}

func jobInput(input Input, job JobEvidence) Input {
	input.Lines = job.Lines
	input.LineSources = job.LineSources
	input.EvidenceVersion = job.EvidenceVersion
	input.JobID = job.ID
	input.JobName = job.Name
	input.JobConclusion = job.Conclusion
	input.Annotations = job.Annotations

	return input
}

func jobSummary(result JobResult) string {
	return fmt.Sprintf(
		"Job %s (%s): %s via %s. %s %s",
		result.Job.ID,
		result.Job.Name,
		result.Selected.Disposition,
		result.Selected.ClassifierID,
		result.Selected.Summary,
		result.Job.URL,
	)
}

func aggregateReview(id, summary string, results []JobResult) Signal {
	signal := reviewSignal(id, summary, nil)

	for _, result := range results {
		signal.Evidence = append(signal.Evidence, jobSummary(result))
		signal.Evidence = append(signal.Evidence, result.reviewEvidence()...)
		signal.Validation = appendUnique(signal.Validation, result.Selected.Validation...)
		signal.Constraints = appendPolicies(signal.Constraints, result.Selected.Constraints...)

		signal.Constraints = appendPolicies(signal.Constraints, result.Selected.Recovery)
		if result.Selected.Requires(RecoveryPagesState) {
			signal.Recovery = RecoveryPagesState
		}
	}

	slices.Sort(signal.Validation)

	return signal
}

// reviewEvidence prefers the selected explanation, then all rule diagnostics,
// then raw evidence. Unknown jobs must still explain why the run needs review.
func (r JobResult) reviewEvidence() []string {
	if len(r.Selected.Evidence) > 0 {
		return r.Selected.Evidence
	}

	if len(r.Matches) == 0 {
		evidence := slices.Clone(r.Job.Lines)

		return append(evidence, r.Job.Annotations...)
	}

	var evidence []string

	for _, match := range r.Matches {
		evidence = append(evidence, match.Evidence...)
	}

	return evidence
}
