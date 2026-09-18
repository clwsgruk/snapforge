package maintenance

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/harness"
)

func findingExecutionID(input findingInput, writes bool, revision string) string {
	mode := "observe"
	if writes {
		mode = "writes"
	}

	return fmt.Sprintf("finding:%s:%d:%s:%s", safe(input.Finding.ID), input.RunAttempt, mode, revision)
}

func classificationRecord(input findingInput, signal triage.Signal) harness.Classification {
	return harness.Classification{
		ID:            classificationID(input.Finding.ID, input.ObservationRef, triage.PolicyRevision, signal.ClassifierID),
		FindingID:     input.Finding.ID,
		Repository:    input.Finding.Repository,
		ClassifierID:  signal.ClassifierID,
		Disposition:   signal.Disposition,
		Confidence:    signal.Confidence,
		Summary:       signal.Summary,
		Evidence:      signal.Evidence,
		Authoritative: signal.Authoritative,
		CreatedAt:     time.Now().UTC(),
	}
}

// classificationID preserves immutable identities across live and historical policies.
func classificationID(findingID, observationRef, policyRevision, classifierID string) string {
	hash := sha256.Sum256([]byte(findingID + "\x00" + observationRef + "\x00" + policyRevision + "\x00" + classifierID))

	return "classification-" + hex.EncodeToString(hash[:16])
}
