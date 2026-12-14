package repair

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// ErrInvalidReservation reports that a dispatch or its evidence does not match
// the published reservation.
var ErrInvalidReservation = errors.New("repair dispatch has no matching published reservation")

// AdmissionBinding identifies a dispatched repair and its already spent budget.
type AdmissionBinding struct {
	OperationID     string
	Subject         operation.Subject
	Lineage         operation.Lineage
	RequestID       string
	RepairIteration int
	observation     *databranch.RepairObservation
}

// AdmissionEvidence binds the current finding and classification. Initial
// repairs also get an exact failed head and workflow from published observations.
type AdmissionEvidence struct {
	Finding        observation.Finding
	Classification observation.Classification
	FailedHeadSHA  string
	WorkflowPath   string
}

// Pending reports whether the dashboard has the exact reservation and budget.
func (b AdmissionBinding) Pending(dashboard databranch.Dashboard) bool {
	return slices.ContainsFunc(dashboard.Operations, func(item databranch.Operation) bool {
		return item.ID == b.OperationID && item.Kind == operation.KindRepair && item.Status == operation.StatusPending &&
			item.Subject == b.Subject && item.Lineage == b.Lineage && item.RequestID == b.RequestID &&
			item.Budget != nil && item.Budget.UsedIterations == b.RepairIteration
	})
}

// Evidence resolves the published finding and latest authoritative source
// classification. Automatic repairs require current scan coverage, and initial
// repairs require the same workflow attempt that produced the finding.
func (b AdmissionBinding) Evidence(dashboard databranch.Dashboard) (AdmissionEvidence, error) {
	index := slices.IndexFunc(dashboard.Findings, func(item observation.Finding) bool {
		return item.ID == b.Subject.FindingID && item.Repository == b.Subject.Repository && item.Status == observation.FindingOpen
	})
	if index < 0 {
		return AdmissionEvidence{}, ErrInvalidReservation
	}

	finding := dashboard.Findings[index]

	classification := databranch.LatestClassification(dashboard.Classifications, finding.Repository, finding.ID)
	if classification == nil || !classification.Authoritative || classification.Disposition != observation.NonTransient {
		return AdmissionEvidence{}, ErrInvalidReservation
	}

	if b.observation != nil && (finding.ObservationRef != b.observation.ObservationRef ||
		!finding.LastSeenAt.Equal(b.observation.ObservedAt) || classification.ID != b.observation.ClassificationID) {
		return AdmissionEvidence{}, ErrInvalidReservation
	}

	if b.RequestID == "" && !b.currentAutomaticSource(dashboard, finding) {
		return AdmissionEvidence{}, ErrInvalidReservation
	}

	evidence := AdmissionEvidence{Finding: finding, Classification: *classification}
	if b.RepairIteration > 0 {
		return evidence, nil
	}

	for _, run := range dashboard.Observations.FailedRuns {
		if finding.Kind == "failed-run" && run.Repository == finding.Repository && run.ID > 0 && run.Attempt > 0 &&
			run.AttemptURL() == finding.SourceURL && finding.Fingerprint == "failed-run:"+run.WorkflowKind+":"+run.HeadSHA &&
			repairRequestGitSHA.MatchString(run.HeadSHA) && operation.ValidRepairWorkflowPath(run.Path) {
			evidence.FailedHeadSHA, evidence.WorkflowPath = run.HeadSHA, run.Path

			return evidence, nil
		}
	}

	return AdmissionEvidence{}, ErrInvalidReservation
}

func (b AdmissionBinding) currentAutomaticSource(dashboard databranch.Dashboard, finding observation.Finding) bool {
	subject := operation.Subject{Repository: finding.Repository, FindingID: finding.ID}
	if b.Lineage.RetryOf != "" || b.OperationID != operation.AutomaticRepairID(finding.Repository, finding.ID) ||
		dashboard.DismissedRepairs()[subject] || dashboard.RepairCovered(subject, b.OperationID) {
		return false
	}

	if b.observation != nil {
		_, eligible := databranch.CurrentSourceDefect(finding, dashboard.Classifications)

		return eligible && databranch.HasCurrentRepairCoverage(dashboard.LastScan, dashboard.Coverage, finding)
	}

	return hasCurrentRepairCoverage(dashboard, finding)
}

func hasCurrentRepairCoverage(dashboard databranch.Dashboard, finding observation.Finding) bool {
	parts := strings.SplitN(finding.ObservationRef, ":", 4)
	if dashboard.LastScan == nil || len(parts) != 4 || parts[0] != "scan" || parts[1] != dashboard.LastScan.ID || parts[3] != finding.Repository {
		return false
	}

	return databranch.HasCurrentRepairCoverage(dashboard.LastScan, dashboard.Coverage, finding)
}

// ValidateGuidance verifies the dispatch guidance against the published operator
// decision. An automatic dispatch has no decision or guidance.
func (b AdmissionBinding) ValidateGuidance(decision databranch.Operation, guidance string) error {
	if b.RequestID == "" && guidance == "" {
		return nil
	}

	decisionID, err := operation.IDForRequest(operation.KindDecision, b.RequestID)
	if err != nil || decision.ID != decisionID || decision.Kind != operation.KindDecision || decision.RequestID != b.RequestID ||
		decision.Subject.Repository != b.Subject.Repository || decision.Subject.FindingID != b.Subject.FindingID || decision.Intent == nil {
		return ErrInvalidReservation
	}

	if b.RepairIteration == 0 && decision.Outcome == operation.OutcomeRetryRequested && decision.Intent.Action == operation.ActionRetry && guidance == "" {
		return nil
	}

	if b.RepairIteration <= 0 || decision.Outcome != operation.OutcomeRevisionRequested || decision.Intent.Action != operation.ActionRevise ||
		guidance == "" || !operation.IsDiagnostic(guidance) ||
		decision.Intent.GuidanceDigest != operation.NewIntent(operation.ActionRevise, "", "", guidance).GuidanceDigest {
		return ErrInvalidReservation
	}

	return nil
}

// RevisionEvidence returns an unexpired, valid candidate ref from the bound
// predecessor only if it spent the same budget specified by the dispatch.
func (b AdmissionBinding) RevisionEvidence(predecessor databranch.Operation, terminalEventID string, now time.Time) (operation.EvidenceRef, error) {
	if predecessor.ID != b.Lineage.ParentOperationID || predecessor.Subject != b.Subject || predecessor.Kind != operation.KindRepair ||
		predecessor.Status != operation.StatusSucceeded || predecessor.Outcome != operation.OutcomeValidated ||
		predecessor.Budget == nil || predecessor.Budget.UsedIterations != b.RepairIteration || !operation.ValidIdentifier(terminalEventID) {
		return operation.EvidenceRef{}, ErrInvalidReservation
	}

	for _, ref := range predecessor.Evidence {
		if ref.Kind == "repair-candidate" && ref.ExpiresAt.After(now) && ref.Validate() == nil {
			return ref, nil
		}
	}

	return operation.EvidenceRef{}, ErrInvalidReservation
}

// MatchesRevisionEnvelope verifies that the downloaded terminal event binds the
// same predecessor, controller, budget, and candidate as the published record.
func (b AdmissionBinding) MatchesRevisionEnvelope(previous operation.Envelope, controller, terminalEventID string, ref operation.EvidenceRef) bool {
	return previous.EventID == terminalEventID && previous.OperationID == b.Lineage.ParentOperationID && previous.Subject == b.Subject &&
		previous.Run != nil && previous.Run.Repository == controller && previous.RepairIteration == b.RepairIteration && slices.Contains(previous.Evidence, ref)
}
