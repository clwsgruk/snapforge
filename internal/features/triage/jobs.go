package triage

import (
	"context"
	"fmt"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
)

// JobEvidence binds diagnostics to one immutable job, never a successful sibling.
type JobEvidence struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	URL         string   `json:"url"`
	Conclusion  string   `json:"conclusion"`
	Lines       []string `json:"lines"`
	Annotations []string `json:"annotations"`
	Complete    bool     `json:"complete"`
}

// JobResult retains all matching rule signals and the selected per-job decision.
type JobResult struct {
	Job      JobEvidence `json:"job"`
	Selected Signal      `json:"selected"`
	Signals  []Signal    `json:"signals"`
}

// ClassifyJobs evaluates rules for every job before considering any agent.
// Missing evidence, mixed dispositions, or a known failure plus an unknown job
// require operator review. Successful/skipped jobs never contribute evidence.
func (s *Service) ClassifyJobs(ctx context.Context, input Input, jobs []JobEvidence, complete bool) (Signal, []JobResult, error) {
	if input.Finding.Repository == "" {
		return Signal{}, nil, fmt.Errorf("triage requires one repository")
	}
	results := []JobResult{}
	known, unknown := false, false
	for _, job := range jobs {
		if job.Conclusion == "success" || job.Conclusion == "skipped" || isDependentMatrixCancellation(job) {
			continue
		}
		candidate := jobInput(input, job)
		selected, signals, err := s.classifyRules(ctx, candidate)
		if err != nil {
			return Signal{}, results, fmt.Errorf("classify job %s: %w", job.ID, err)
		}
		if !selected.Matched {
			selected = Signal{ClassifierID: "unclassified", Matched: true, Disposition: harness.Unknown}
		}
		known = known || selected.Authoritative
		unknown = unknown || !selected.Authoritative
		complete = complete && job.Complete && job.ID != ""
		results = append(results, JobResult{Job: job, Selected: selected, Signals: signals})
	}
	if len(results) == 0 || !complete {
		return aggregateReview("incomplete-evidence", "Failed-job evidence is incomplete; inspect the exact attempt before requesting a rerun or repair.", results), results, nil
	}
	if known && unknown {
		return aggregateReview("mixed-job-evidence", "Some failed jobs have a known cause and others do not; review each job before choosing a run-level action.", results), results, nil
	}
	for _, result := range results {
		if result.Selected.ReviewRequired {
			return aggregateReview("mixed-job-evidence", "Conflicting diagnostics require job-level review.", results), results, nil
		}
	}
	if !known {
		for index := range results {
			// An ordinary cancellation is not a request for an agent to invent a repair.
			if results[index].Job.Conclusion == "cancelled" {
				continue
			}
			selected, signals, err := s.classifyAgent(ctx, jobInput(input, results[index].Job), results[index].Signals)
			if err != nil {
				return Signal{}, results, err
			}
			results[index].Selected, results[index].Signals = selected, signals
		}
	}
	first := results[0].Selected
	for _, result := range results {
		if !result.Selected.Authoritative || result.Selected.Disposition != first.Disposition || result.Selected.Recovery != first.Recovery {
			if len(results) == 1 {
				return aggregateReview("unclassified-job", "The failed job does not have an authoritative recovery or repair decision; review this job.", results), results, nil
			}
			return aggregateReview("mixed-job-evidence", "Failed jobs do not share an authoritative recovery or repair decision; review each job.", results), results, nil
		}
	}
	if len(results) == 1 {
		return first, results, nil
	}
	aggregate := first
	aggregate.ClassifierID = "job-consensus"
	aggregate.Summary = "All failed jobs agree: " + string(first.Disposition) + "."
	aggregate.Evidence = nil
	for _, result := range results {
		aggregate.Evidence = append(aggregate.Evidence, jobSummary(result))
		aggregate.Evidence = append(aggregate.Evidence, result.Selected.Evidence...)
		aggregate.Validation = appendUnique(aggregate.Validation, result.Selected.Validation...)
		if result.Selected.Confidence < aggregate.Confidence {
			aggregate.Confidence = result.Selected.Confidence
		}
	}
	return aggregate, results, nil
}

func isDependentMatrixCancellation(job JobEvidence) bool {
	if job.Conclusion != "cancelled" {
		return false
	}
	for _, annotation := range job.Annotations {
		lower := strings.ToLower(strings.TrimSpace(annotation))
		if strings.HasPrefix(lower, "the strategy configuration was canceled because ") && strings.HasSuffix(lower, " failed") {
			return true
		}
	}
	return false
}

func jobInput(input Input, job JobEvidence) Input {
	input.Lines = append(append([]string(nil), job.Lines...), job.Annotations...)
	input.JobID, input.JobName, input.Annotations = job.ID, job.Name, job.Annotations
	return input
}

func jobSummary(result JobResult) string {
	return fmt.Sprintf("Job %s (%s): %s via %s. %s %s", result.Job.ID, result.Job.Name, result.Selected.Disposition, result.Selected.ClassifierID, result.Selected.Summary, result.Job.URL)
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
		if result.Selected.Recovery == "pages-state" {
			signal.Recovery = result.Selected.Recovery
		}
	}
	return signal
}
