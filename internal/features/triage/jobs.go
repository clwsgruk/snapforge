package triage

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
)

// JobEvidence binds diagnostics to one immutable job, never a successful sibling.
type JobEvidence struct {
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

// JobResult retains all matching rule signals and the selected per-job decision.
type JobResult struct {
	Job            JobEvidence `json:"job"`
	Selected       Signal      `json:"selected"`
	Signals        []Match     `json:"signals"`
	ExcludedReason string      `json:"excluded_reason,omitempty"`
}

// ClassifyJobs evaluates every participating job before considering an agent.
// Incomplete evidence, conflicting diagnoses, and known plus unknown jobs require
// review. Excluded matrix cancellations remain in the returned audit results.
func (s *Service) ClassifyJobs(ctx context.Context, input Input, jobs []JobEvidence, complete bool) (Signal, []JobResult, error) {
	if input.Finding.Repository == "" {
		return Signal{}, nil, fmt.Errorf("triage requires one repository")
	}

	evaluation, err := s.evaluateJobs(ctx, input, jobs, complete)
	if err != nil {
		return Signal{}, evaluation.auditResults(), err
	}

	decision, err := s.resolveJobs(ctx, input, evaluation.participating, evaluation.complete)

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
				Disposition:  harness.Unknown,
			}
		}

		evaluation.complete = evaluation.complete && completeJobEvidence(job)
		evaluation.participating = append(evaluation.participating, JobResult{
			Job:      job,
			Selected: selected,
			Signals:  matches,
		})
	}

	return evaluation, nil
}

func completeJobEvidence(job JobEvidence) bool {
	if !job.Complete || job.ID == "" || job.OmittedDiagnostics {
		return false
	}

	return job.EvidenceVersion == 0 || validSources(job.Lines, job.LineSources, job.EvidenceVersion)
}

func (s *Service) resolveJobs(ctx context.Context, input Input, results []JobResult, complete bool) (Signal, error) {
	if len(results) == 0 || !complete {
		return aggregateReview(
			"incomplete-evidence",
			"Failed-job evidence is incomplete; inspect the exact attempt before requesting a rerun or repair.",
			results,
		), nil
	}

	known, unknown := false, false

	for _, result := range results {
		known = known || result.Selected.Authoritative
		unknown = unknown || !result.Selected.Authoritative
		if result.Selected.ReviewRequired {
			return aggregateReview("mixed-job-evidence", "Conflicting diagnostics require job-level review.", results), nil
		}
	}

	if known && unknown {
		return aggregateReview(
			"mixed-job-evidence",
			"Some failed jobs have a known cause and others do not; review each job before choosing a run-level action.",
			results,
		), nil
	}

	if !known {
		for index := range results {
			job := &results[index]
			// Cancellation never asks an agent to invent a repair.
			if job.Job.Conclusion == "cancelled" {
				continue
			}

			selected, matches, err := s.classifyAgent(ctx, jobInput(input, job.Job), job.Signals)
			if err != nil {
				return Signal{}, err
			}

			job.Selected = selected
			job.Signals = matches
		}
	}

	return jobConsensus(results), nil
}

func jobConsensus(results []JobResult) Signal {
	first := results[0].Selected

	for _, result := range results {
		selected := result.Selected
		agrees := selected.Disposition == first.Disposition && selected.Recovery == first.Recovery
		if !selected.Authoritative || !agrees {
			if len(results) == 1 {
				return aggregateReview(
					"unclassified-job",
					"The failed job does not have an authoritative recovery or repair decision; review this job.",
					results,
				)
			}

			return aggregateReview(
				"mixed-job-evidence",
				"Failed jobs do not share an authoritative recovery or repair decision; review each job.",
				results,
			)
		}
	}

	if len(results) == 1 {
		return first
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

		if lower != "the operation was canceled." && lower != "the operation was cancelled." {
			return false
		}
	}

	return dependent
}

func jobInput(input Input, job JobEvidence) Input {
	input.Lines = job.Lines
	input.LineSources = job.LineSources
	input.EvidenceVersion = job.EvidenceVersion
	input.JobID = job.ID
	input.JobName = job.Name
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
		if len(result.Selected.Evidence) > 0 {
			signal.Evidence = append(signal.Evidence, result.Selected.Evidence...)
		} else {
			// Retain the actual unknown job's diagnostics for operator review,
			// especially compiler errors that contradict a sibling's outage.
			for _, matched := range result.Signals {
				signal.Evidence = append(signal.Evidence, matched.Evidence...)
			}

			if len(result.Signals) == 0 {
				signal.Evidence = append(signal.Evidence, result.Job.Lines...)
				signal.Evidence = append(signal.Evidence, result.Job.Annotations...)
			}
		}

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
