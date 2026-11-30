package branch

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/operation"
)

var agentImagePattern = regexp.MustCompile(`^ghcr\.io/[A-Za-z0-9_.:/-]+@sha256:[0-9a-f]{64}$`)

// ValidAgentImage reports whether image is a full GHCR reference pinned by SHA-256.
func ValidAgentImage(image string) bool { return agentImagePattern.MatchString(image) }

func (d *Dispatcher) repairInputs(view View, request DispatchRequest, target dispatchTarget) (map[string]string, error) {
	if !ValidAgentImage(d.agentImage) {
		return nil, fmt.Errorf("%w: repair agent image is not configured with a GHCR digest", ErrActionRefused)
	}

	if request.Action == operation.ActionRevise && strings.TrimSpace(request.Guidance) == "" {
		return nil, fmt.Errorf("%w: revision guidance is required", ErrActionRefused)
	}

	var finding *harness.Finding

	for index := range view.Findings {
		candidate := &view.Findings[index]
		if candidate.ID == target.subject.FindingID && candidate.Repository == target.subject.Repository && candidate.Status == harness.FindingOpen {
			finding = candidate

			break
		}
	}

	if finding == nil {
		return nil, fmt.Errorf("%w: repair finding is not open at this snapshot", ErrActionRefused)
	}

	var classification *harness.Classification

	for index := range view.ClassificationHistory {
		candidate := &view.ClassificationHistory[index]
		if candidate.FindingID == finding.ID && candidate.Repository == finding.Repository && candidate.Authoritative &&
			candidate.Disposition == harness.NonTransient && (classification == nil || candidate.Revision > classification.Revision) {
			classification = candidate
		}
	}

	if classification == nil || classification.Summary == "" {
		return nil, fmt.Errorf("%w: authoritative source-defect classification is unavailable", ErrActionRefused)
	}

	evidenceLines := classification.Evidence
	if evidenceLines == nil {
		evidenceLines = []string{}
	}

	evidence, err := json.Marshal(evidenceLines)
	if err != nil {
		return nil, fmt.Errorf("encode classification evidence: %w", err)
	}

	iteration := 0
	prefix := "op-repair-retry-"
	baseSHA := ""

	if request.Action == operation.ActionRevise {
		prefix = "op-repair-revision-"

		iteration, err = repairIterations(view, target.lineage.ParentOperationID)
		if err != nil || iteration < 1 || iteration >= operation.MaxRepairIterations || target.review == nil {
			return nil, fmt.Errorf("%w: revision has no remaining iteration budget or bound base", ErrActionRefused)
		}

		baseSHA = target.review.BaseSHA
	}

	repairOperationID := prefix + request.RequestID
	if !operation.ValidIdentifier(repairOperationID) {
		return nil, fmt.Errorf("%w: request ID is too long for a repair operation", ErrActionRefused)
	}

	return map[string]string{
		"repair_operation_id": repairOperationID, "repair_iteration": strconv.Itoa(iteration),
		"finding_summary": finding.Summary, "classification_summary": classification.Summary,
		"classification_evidence_json": string(evidence), "base_sha": baseSHA,
		"context_ref": finding.ObservationRef, "agent_image": d.agentImage,
	}, nil
}

func repairIterations(view View, operationID string) (int, error) {
	for _, op := range view.Operations {
		if op.ID != operationID || op.Kind != operation.KindRepair {
			continue
		}

		if op.Budget != nil {
			return op.Budget.UsedIterations, nil
		}

		return len(op.Attempts), nil
	}

	return 0, fmt.Errorf("%w: parent repair is unavailable", ErrActionRefused)
}
