package action

import (
	"slices"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

// ClassificationEffectRoute narrows dispatch to the automatic rerun reserved
// for the exact transient verdict of this published classifier run.
func ClassificationEffectRoute(dashboard snapshot.Dashboard, id string, run operation.Run) (operation.Run, snapshot.Dashboard, bool) {
	scan := dashboard.LastScan
	if scan == nil || scan.Run.Repository != run.Repository || scan.Run.Workflow != "monitor.yml" {
		return operation.Run{}, snapshot.Dashboard{}, false
	}

	for _, op := range dashboard.Operations {
		if op.ID != id || !matchesClassificationRun(op, run) {
			continue
		}

		if !hasCurrentClassification(dashboard, op) {
			return operation.Run{}, snapshot.Dashboard{}, false
		}

		if scoped, ok := scopeClassificationEffect(dashboard, scan, op); ok {
			return scan.Run, scoped, true
		}
	}

	return operation.Run{}, snapshot.Dashboard{}, false
}

func matchesClassificationRun(op snapshot.Operation, run operation.Run) bool {
	return op.Kind == operation.KindClassify && op.Status == operation.StatusSucceeded && op.ClassificationResult != nil &&
		op.ClassificationResult.Disposition == observation.Transient && slices.ContainsFunc(op.Phases, func(phase snapshot.Phase) bool {
		return phase.Run == run && phase.Status == snapshot.PhaseSuccess
	})
}

func hasCurrentClassification(dashboard snapshot.Dashboard, op snapshot.Operation) bool {
	source := op.ClassificationResult.Source
	latest := snapshot.LatestClassification(dashboard.Classifications, op.Subject.Repository, op.Subject.FindingID)

	return latest != nil && latest.Authoritative && latest.Disposition == observation.Transient &&
		latest.ID == operation.AssessmentID(source.FindingID, source.ObservationRef, source.PolicyRevision, operation.ClassifierAgentID)
}

func scopeClassificationEffect(dashboard snapshot.Dashboard, scan *snapshot.Scan, op snapshot.Operation) (snapshot.Dashboard, bool) {
	source := op.ClassificationResult.Source
	repository := op.Subject.Repository

	for _, finding := range dashboard.Findings {
		if finding.Repository == repository && source.MatchesFinding(finding) &&
			snapshot.HasCurrentRepairCoverage(scan, dashboard.Coverage, finding) {
			effectID, _ := operation.AutomaticEffectIDs(repository, finding.ID)

			return scopedEffectDashboard(dashboard, effectID), true
		}
	}

	return snapshot.Dashboard{}, false
}

func scopedEffectDashboard(dashboard snapshot.Dashboard, effectID string) snapshot.Dashboard {
	operations := dashboard.Operations

	dashboard.Operations = nil

	for _, effect := range operations {
		if effect.ID == effectID {
			dashboard.Operations = append(dashboard.Operations, effect)
		}
	}

	return dashboard
}
