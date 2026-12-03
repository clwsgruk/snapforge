package scan

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/triage"
)

var errFindingRunAbsent = errors.New("failed run is absent from its observation")

func assessFailedRuns(ctx context.Context, service *triage.Service, findingList []observation.Finding, observed map[string]any, reference string, assessedAt time.Time) ([]triage.Assessment, error) {
	assessments := make([]triage.Assessment, 0)

	for _, finding := range findingList {
		if finding.Kind != "failed-run" {
			continue
		}

		run, details, err := findingRun(finding, observed)
		if err != nil {
			return assessments, err
		}

		complete, _ := details["evidence_complete"].(bool)

		acquired, err := databranch.DecodeJobEvidence(details["job_evidence"])
		if err != nil {
			return assessments, fmt.Errorf("decode job evidence for %s: %w", finding.ID, err)
		}

		assessment, err := service.Assess(ctx, triage.AssessmentInput{
			Finding:        finding,
			ObservationRef: reference,
			BaseSHA:        run.HeadSHA,
			WorkflowPath:   run.Path,
			Jobs:           assessmentJobs(acquired),
			Complete:       complete,
			AssessedAt:     assessedAt,
		})
		if err != nil {
			return assessments, fmt.Errorf("classify %s: %w", finding.ID, err)
		}

		assessments = append(assessments, assessment)
	}

	return assessments, nil
}

func findingRun(finding observation.Finding, observed map[string]any) (observation.WorkflowRun, map[string]any, error) {
	for _, value := range objectList(observed["failed_runs"]) {
		var run observation.WorkflowRun
		if err := convertJSON(value, &run); err != nil {
			return observation.WorkflowRun{}, nil, fmt.Errorf("decode run for %s: %w", finding.ID, err)
		}

		if "failed-run:"+run.WorkflowKind+":"+run.HeadSHA == finding.Fingerprint {
			details, _ := value["details"].(map[string]any)

			return run, details, nil
		}
	}

	return observation.WorkflowRun{}, nil, fmt.Errorf("%w: %s", errFindingRunAbsent, finding.ID)
}

func utcWholeSeconds(value time.Time) bool {
	return !value.IsZero() && value.Location() == time.UTC && value.Nanosecond() == 0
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
