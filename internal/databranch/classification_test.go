package databranch

import (
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
)

func TestAutomaticRepairRequiresAnUnambiguousCurrentObservation(t *testing.T) {
	t.Parallel()

	now := time.Unix(1700000000, 0).UTC()
	finding := observation.Finding{ID: "finding-failure", Repository: "org/app", Kind: "failed-run", Status: observation.FindingOpen, LastSeenAt: now}

	defect := observation.Classification{
		ID: "classification-defect", Repository: finding.Repository, FindingID: finding.ID, CreatedAt: now, Revision: 2,
		Authoritative: true, Disposition: observation.NonTransient, Summary: "Source defect.",
	}
	if _, ok := CurrentSourceDefect(finding, []observation.Classification{defect}); !ok {
		t.Fatal("current source defect suppressed")
	}

	blocked := defect

	blocked.ID, blocked.Disposition = "classification-blocked", observation.Blocked
	for _, history := range [][]observation.Classification{{defect, blocked}, {blocked, defect}} {
		if _, ok := CurrentSourceDefect(finding, history); ok {
			t.Fatal("conflicting classifications authorized automatic repair")
		}
	}

	defect.CreatedAt = now.Add(-time.Hour)
	blocked.Revision = 1

	history := []observation.Classification{blocked, defect}
	if latest := LatestClassification(history, finding.Repository, finding.ID); latest == nil || latest.ID != defect.ID {
		t.Fatalf("revision-based selection = %+v", latest)
	}

	if latest, ok := CurrentSourceDefect(finding, history); ok || latest.ID != blocked.ID {
		t.Fatalf("automatic repair selected %+v, eligible=%t", latest, ok)
	}
}
