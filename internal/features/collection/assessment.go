package collection

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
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

		acquired, err := snapshot.DecodeJobEvidence(details["job_evidence"])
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

func validAssessments(repository RepositoryResult) bool {
	expected := make(map[string]observation.Finding)

	for _, finding := range repository.Findings {
		if finding.Kind == "failed-run" {
			expected[finding.ID] = finding
		}
	}

	seen := make(map[string]bool)

	for _, assessment := range repository.Assessments {
		finding, ok := expected[assessment.Classification.FindingID]
		if !ok || seen[finding.ID] || !assessment.ValidFor(finding, repository.ObservationRef, repository.CollectedAt) {
			return false
		}

		seen[finding.ID] = true
	}

	return !repository.Complete || len(seen) == len(expected)
}

func validFinding(repository RepositoryResult, finding observation.Finding) bool {
	if !scanIdentifier.MatchString(finding.ID) || finding.ID != findingIdentifier(repository.Repository, finding.Fingerprint) ||
		finding.Repository != repository.Repository || finding.ObservationRef != repository.ObservationRef ||
		finding.Status != observation.FindingOpen || !finding.ResolvedAt.IsZero() ||
		!operation.IsDiagnostic(finding.Kind) || !operation.IsDiagnostic(finding.Fingerprint) ||
		!operation.IsDiagnostic(finding.Summary) || !operation.IsDiagnostic(finding.ObservationRef) ||
		publishedURL(finding.SourceURL) != finding.SourceURL {
		return false
	}

	switch finding.Kind {
	case "failed-run", "testing-issue", "pull-request":
	default:
		return false
	}

	return utcWholeSeconds(finding.FirstSeenAt) && utcWholeSeconds(finding.LastSeenAt) &&
		finding.FirstSeenAt.Equal(repository.CollectedAt) && finding.LastSeenAt.Equal(repository.CollectedAt)
}

func utcWholeSeconds(value time.Time) bool {
	return !value.IsZero() && value.Location() == time.UTC && value.Nanosecond() == 0
}

func assessmentJobs(jobs []snapshot.JobEvidence) []triage.JobEvidence {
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
