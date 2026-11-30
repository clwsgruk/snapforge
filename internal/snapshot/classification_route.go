package snapshot

import (
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// CurrentClassificationSource verifies that a reservation still matches the
// current open finding, exact failed attempt and only current assessment.
func CurrentClassificationSource(d Dashboard, op Operation) (harness.Finding, bool) {
	source := op.ClassificationSource
	if op.Kind != operation.KindClassify || source == nil ||
		source.PolicyRevision != operation.ClassificationPolicyRevision ||
		source.ClassificationID(op.Subject.Repository) != op.ID || source.FindingID != op.Subject.FindingID {
		return harness.Finding{}, false
	}

	var finding harness.Finding

	for _, item := range d.Findings {
		if item.Repository == op.Subject.Repository && source.MatchesFinding(item) {
			finding = item

			break
		}
	}

	if finding.ID == "" || !HasCurrentRepairCoverage(d.LastScan, d.Coverage, finding) {
		return harness.Finding{}, false
	}

	seenRun := false

	for _, run := range d.Observations.FailedRuns {
		if source.MatchesRun(finding.Repository, run) {
			seenRun = true

			break
		}
	}

	if !seenRun {
		return harness.Finding{}, false
	}

	seenAssessment := false

	for _, assessment := range d.Classifications {
		if assessment.Repository != finding.Repository || assessment.FindingID != finding.ID || assessment.CreatedAt.Before(source.ObservedAt) {
			continue
		}

		if !source.MatchesAssessment(finding.Repository, assessment) || seenAssessment {
			return harness.Finding{}, false
		}

		seenAssessment = true
	}

	return finding, seenAssessment
}
