package snapshot

import (
	"slices"

	"github.com/clwsgruk/snapforge/internal/harness"
)

// CurrentSourceDefect returns an authoritative classification of the finding's
// latest scanned observation. Equal-time conflicting classifications cannot
// authorize an automatic repair.
func CurrentSourceDefect(finding harness.Finding, classifications []harness.Classification) (harness.Classification, bool) {
	latest, ok := currentScannedClassification(finding, classifications)

	return latest, ok && latest.Disposition == harness.NonTransient
}

func currentScannedClassification(finding harness.Finding, classifications []harness.Classification) (harness.Classification, bool) {
	if finding.Status != harness.FindingOpen || finding.Kind != "failed-run" || finding.LastSeenAt.IsZero() {
		return harness.Classification{}, false
	}

	var latest harness.Classification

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
func HasCurrentRepairCoverage(scan *Scan, coverage []RepositoryCoverage, finding harness.Finding) bool {
	if scan == nil || (scan.Status != ScanComplete && scan.Status != ScanIncomplete) ||
		slices.Contains(scan.MissingRepositories, finding.Repository) {
		return false
	}

	return slices.ContainsFunc(coverage, func(entry RepositoryCoverage) bool {
		return entry.Repository == finding.Repository && entry.ScanID == scan.ID && !entry.Stale &&
			entry.CollectedAt.Equal(finding.LastSeenAt)
	})
}
