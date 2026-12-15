package scan

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/triage"
)

var errFindingRunAbsent = errors.New("failed run is absent from its observation")

func (result *RepositoryResult) assessFailedRuns(ctx context.Context, service *triage.Service, runs map[string]failedRun) error {
	for _, finding := range result.Findings {
		if finding.Kind != "failed-run" {
			continue
		}

		run, ok := runs[finding.Fingerprint]
		if !ok {
			return fmt.Errorf("%w: %s", errFindingRunAbsent, finding.ID)
		}

		assessment, err := service.Assess(ctx, triage.AssessmentInput{
			Finding: finding, ObservationRef: finding.ObservationRef, AssessedAt: finding.LastSeenAt,
			BaseSHA: run.HeadSHA, WorkflowPath: run.Path, RunAttempt: run.Attempt,
			Jobs: assessmentJobs(run.Details.Jobs), Complete: run.Details.Complete,
		})
		if err != nil {
			return fmt.Errorf("classify %s: %w", finding.ID, err)
		}

		result.Assessments = append(result.Assessments, assessment)
		if source, ok := run.classificationSource(finding, assessment); ok {
			result.sources = append(result.sources, source)
		}
	}

	return nil
}

func assessmentJobs(jobs []databranch.JobEvidence) []triage.JobEvidence {
	if jobs == nil {
		return nil
	}

	result := make([]triage.JobEvidence, len(jobs))
	for index, job := range jobs {
		var sources []triage.LineSource
		if job.LineSources != nil {
			sources = make([]triage.LineSource, len(job.LineSources))
			for sourceIndex, source := range job.LineSources {
				sources[sourceIndex] = triage.LineSource{Line: source.Line, Segment: source.Segment}
			}
		}

		result[index] = triage.JobEvidence{
			CompletedAt:        job.CompletedAt,
			ID:                 job.ID,
			Name:               job.Name,
			URL:                job.URL,
			Conclusion:         job.Conclusion,
			Lines:              slices.Clone(job.Lines),
			Annotations:        slices.Clone(job.Annotations),
			Complete:           job.Complete,
			EvidenceVersion:    job.EvidenceVersion,
			LineSources:        sources,
			OmittedDiagnostics: job.OmittedDiagnostics,
		}
	}

	return result
}
