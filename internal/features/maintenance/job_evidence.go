package maintenance

import (
	"slices"

	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

// triageJobEvidence preserves the assessment-owned wire shape and isolates its
// slices from acquisition values, matching the previous JSON decoding boundary.
func triageJobEvidence(jobs []snapshot.JobEvidence) []triage.JobEvidence {
	if jobs == nil {
		return nil
	}

	result := make([]triage.JobEvidence, len(jobs))
	for i, job := range jobs {
		var sources []triage.LineSource
		if job.LineSources != nil {
			sources = make([]triage.LineSource, len(job.LineSources))
			for i, source := range job.LineSources {
				sources[i] = triage.LineSource{Line: source.Line, Segment: source.Segment}
			}
		}

		result[i] = triage.JobEvidence{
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
