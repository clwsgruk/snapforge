package collection

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/clwsgruk/snapforge/internal/snapshot"
)

var errIncompleteHistoricalEvidence = errors.New("historical evidence incomplete")

// CollectAttemptEvidence reads one exact historical attempt. It only retrieves
// GitHub data; no findings, notifications or mutation workflows are created.
// Partial evidence is returned alongside an error so the history owner can record
// the gap and retry it without advancing the repository watermark.
func (s *Service) CollectAttemptEvidence(ctx context.Context, run map[string]any, options Options) (map[string]any, error) {
	errorsFound := []any{}

	details := s.failedDetail(ctx, run, options, s.now().UTC().Format("2006-01-02T15:04:05Z"), &errorsFound)

	var messages []string
	for _, e := range errorsFound {
		messages = append(messages, fmt.Sprint(e))
	}

	if !truth(details["evidence_complete"]) {
		messages = append(messages, "attempt job enumeration is incomplete")
	}

	jobs, decodeErr := snapshot.DecodeJobEvidence(details["job_evidence"])
	if decodeErr != nil {
		return details, decodeErr
	}

	for _, job := range jobs {
		if !job.Complete {
			messages = append(messages, fmt.Sprintf("job %s evidence is incomplete", job.ID))
		}
	}

	if len(messages) > 0 {
		return details, fmt.Errorf("%w: %s", errIncompleteHistoricalEvidence, strings.Join(messages, "; "))
	}

	return details, nil
}
