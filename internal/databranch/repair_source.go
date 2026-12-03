package databranch

import (
	"slices"

	"github.com/clwsgruk/snapforge/internal/observation"
)

// CurrentTransientFailure reports whether the current failed observation
// authorizes a retry, including when a prior attempt had a different verdict.
func CurrentTransientFailure(finding observation.Finding, classifications []observation.Classification) bool {
	latest, ok := currentScannedClassification(finding, classifications)

	return ok && latest.Disposition == observation.Transient && (latest.SourceURL == "" || latest.SourceURL == finding.SourceURL)
}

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
