package databranch

import "github.com/clwsgruk/snapforge/internal/observation"

// LatestClassification returns the newest classification for the exact finding
// and repository, including a newer non-authoritative or blocked revision.
func LatestClassification(history []observation.Classification, repository, findingID string) *observation.Classification {
	var latest *observation.Classification

	for index := range history {
		item := &history[index]
		if item.FindingID != findingID || item.Repository != repository {
			continue
		}

		if latest == nil || item.Revision > latest.Revision || (item.Revision == latest.Revision && item.CreatedAt.After(latest.CreatedAt)) {
			latest = item
		}
	}

	return latest
}

// CanRepair requires an open finding and a current authoritative source defect.
func CanRepair(findings []observation.Finding, history []observation.Classification, repository, findingID string) bool {
	for _, finding := range findings {
		if finding.ID == findingID && finding.Repository == repository && finding.Status == observation.FindingOpen {
			latest := LatestClassification(history, repository, findingID)

			return latest != nil && latest.Authoritative && latest.Disposition == observation.NonTransient && latest.Summary != ""
		}
	}

	return false
}
