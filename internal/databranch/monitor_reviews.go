package databranch

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// ActiveMonitorsPath holds the publisher's outstanding monitor attempts and
// the decision subjects waiting for them to finish.
const ActiveMonitorsPath = "runs/active-monitors.json"

// MonitorReviews tracks only outstanding work. A later attempt of the same
// run inherits subjects still waiting for the earlier attempt.
type MonitorReviews struct {
	Attempt  int      `json:"attempt"`
	Subjects []string `json:"subjects,omitempty"`
}

// DecodeActiveMonitors reads the publisher's canonical index keyed by run ID.
// Checking its compact encoding prevents duplicate object keys, case aliases
// and alternative integer spellings from silently discarding a review hold.
func DecodeActiveMonitors(data []byte) (map[int64]MonitorReviews, error) {
	var active map[int64]MonitorReviews
	if err := DecodeRecord(data, &active); err != nil {
		return nil, err
	}

	if active == nil {
		return nil, ErrInvalidRecord
	}

	for id, review := range active {
		if id <= 0 || review.Attempt <= 0 || !slices.IsSorted(review.Subjects) {
			return nil, ErrInvalidRecord
		}

		for i, subject := range review.Subjects {
			if !operation.ValidIdentifier(subject) || (i > 0 && subject == review.Subjects[i-1]) {
				return nil, ErrInvalidRecord
			}
		}
	}

	canonical, err := json.Marshal(active)
	if err != nil {
		return nil, err
	}

	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil || !bytes.Equal(compact.Bytes(), canonical) {
		return nil, ErrInvalidRecord
	}

	return active, nil
}

// MonitorCompletionPath names the immutable end of remediation for an attempt.
func MonitorCompletionPath(id int64, attempt int) string {
	return fmt.Sprintf("runs/%d/attempts/%d/completion.json", id, attempt)
}

// LatestMonitorCompletionPath records the highest settled attempt so a late
// artifact from any earlier attempt cannot reopen the run.
func LatestMonitorCompletionPath(id int64) string {
	return fmt.Sprintf("runs/%d/completion.json", id)
}
