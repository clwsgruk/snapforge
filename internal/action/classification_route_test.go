package action

import (
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"github.com/clwsgruk/snapforge/internal/triage"
	"hegel.dev/go/hegel"
)

func TestClassifierRerunRoutesThroughTheBoundMonitor(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		variant := hegel.Draw(ht, hegel.Integers(0, 4))
		repo := "snapcrafters/test"
		observed := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
		finding := observation.Finding{
			ID: "finding-test", Repository: repo, ObservationRef: "scan:fixture", Kind: "failed-run",
			LastSeenAt: observed, Status: observation.FindingOpen,
			SourceURL: "https://github.com/snapcrafters/test/actions/runs/7/attempts/1",
		}
		source := operation.ClassificationSource{
			FindingID: finding.ID, ObservationRef: finding.ObservationRef, ObservedAt: observed,
			PolicyRevision: triage.PolicyRevision, RunID: 7, RunAttempt: 1,
			HeadSHA: strings.Repeat("a", 40), WorkflowPath: ".github/workflows/check.yml",
			EvidenceDigest: "sha256:" + strings.Repeat("b", 64),
			AssessmentID:   triage.AssessmentID(finding.ID, finding.ObservationRef, "unclassified-job"),
		}
		worker := operation.Run{Repository: "clwsgruk/snapforge", Workflow: operation.ClassificationWorkflow, ID: 22, Attempt: 1}
		monitor := operation.Run{Repository: worker.Repository, Workflow: "monitor.yml", ID: 21, Attempt: 1}
		verdict := operation.ClassificationResult{Source: source, Disposition: observation.Transient, Confidence: 0.9}
		op := snapshot.Operation{
			ID: source.ClassificationID(repo), Subject: operation.Subject{Repository: repo, FindingID: finding.ID},
			Kind: operation.KindClassify, Status: operation.StatusSucceeded, ClassificationResult: &verdict,
			Phases: []snapshot.Phase{{Run: worker, Status: snapshot.PhaseSuccess}},
		}
		effectID, _ := operation.AutomaticEffectIDs(repo, finding.ID)
		d := snapshot.Dashboard{
			LastScan: &snapshot.Scan{ID: "scan-21", Run: monitor, Status: snapshot.ScanComplete},
			Coverage: []snapshot.RepositoryCoverage{{Repository: repo, ScanID: "scan-21", CollectedAt: observed}},
			Findings: []observation.Finding{finding},
			Classifications: []observation.Classification{{
				ID:        operation.AssessmentID(source.FindingID, source.ObservationRef, source.PolicyRevision, operation.ClassifierAgentID),
				FindingID: finding.ID, Repository: repo, Authoritative: true, Disposition: observation.Transient, CreatedAt: observed,
			}},
			Operations: []snapshot.Operation{op, {ID: effectID}, {ID: "not-this-effect"}},
		}

		switch variant {
		case 1:
			worker.Attempt++
		case 2:
			d.Coverage[0].Stale = true
		case 3:
			d.Classifications[0].Authoritative = false
		case 4:
			d.Operations[0].ClassificationResult.Disposition = observation.NonTransient
		}

		run, scoped, ok := ClassificationEffectRoute(d, op.ID, worker)
		if variant != 0 {
			if ok {
				ht.Fatal("stale, unbound or unauthoritative verdict can dispatch a rerun")
			}

			return
		}

		if !ok || run != monitor || len(scoped.Operations) != 1 || scoped.Operations[0].ID != effectID {
			ht.Fatalf("classifier failed to scope rerun to its monitor and finding: %+v %+v", run, scoped.Operations)
		}
	})
}
