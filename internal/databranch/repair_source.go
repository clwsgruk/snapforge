package databranch

import (
	"slices"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// CurrentSourceDefect returns an authoritative classification of the finding's
// latest scanned observation. Equal-time conflicting classifications cannot
// authorize an automatic repair.
func CurrentSourceDefect(finding observation.Finding, classifications []observation.Classification) (observation.Classification, bool) {
	latest, ok := currentScannedClassification(finding, classifications)

	return latest, ok && latest.Disposition == observation.NonTransient
}

func currentScannedClassification(finding observation.Finding, classifications []observation.Classification) (observation.Classification, bool) {
	if finding.Status != observation.FindingOpen || finding.Kind != "failed-run" || finding.LastSeenAt.IsZero() {
		return observation.Classification{}, false
	}

	var latest observation.Classification

	ambiguous := false

	for _, candidate := range classifications {
		if candidate.FindingID != finding.ID || candidate.Repository != finding.Repository {
			continue
		}

		switch {
		case latest.ID == "" || candidate.CreatedAt.After(latest.CreatedAt) ||
			(candidate.CreatedAt.Equal(latest.CreatedAt) && candidate.Revision > latest.Revision):
			latest = candidate
			ambiguous = false
		case candidate.CreatedAt.Equal(latest.CreatedAt) && candidate.Revision == latest.Revision && candidate.ID != latest.ID:
			ambiguous = true
		}
	}

	eligible := !ambiguous && latest.ID != "" && latest.CreatedAt.Equal(finding.LastSeenAt) &&
		latest.Authoritative

	return latest, eligible
}

// HasCurrentRepairCoverage reports whether the finding was observed in a
// complete repository result included in the latest published scan.
func HasCurrentRepairCoverage(scan *Scan, coverage []RepositoryCoverage, finding observation.Finding) bool {
	if scan == nil || (scan.Status != ScanComplete && scan.Status != ScanIncomplete) ||
		slices.Contains(scan.MissingRepositories, finding.Repository) {
		return false
	}

	return slices.ContainsFunc(coverage, func(entry RepositoryCoverage) bool {
		return entry.Repository == finding.Repository && entry.ScanID == scan.ID && !entry.Stale &&
			entry.CollectedAt.Equal(finding.LastSeenAt)
	})
}

// DismissedRepairs indexes signed operator dismissals by repository and finding.
// A later scan or classification can observe the same failed commit again.
func (d Dashboard) DismissedRepairs() map[operation.Subject]bool {
	dismissed := make(map[operation.Subject]bool)

	for _, op := range d.Operations {
		if op.Kind == operation.KindDecision && op.Outcome == operation.OutcomeDismissed {
			dismissed[operation.Subject{Repository: op.Subject.Repository, FindingID: op.Subject.FindingID}] = true
		}
	}

	return dismissed
}
