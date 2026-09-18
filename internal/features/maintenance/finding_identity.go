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
	hash := sha256.Sum256([]byte(input.Finding.ID + "\x00" + input.ObservationRef + "\x00" + triage.PolicyRevision + "\x00" + signal.ClassifierID))

	return harness.Classification{
		ID:            "classification-" + hex.EncodeToString(hash[:16]),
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
