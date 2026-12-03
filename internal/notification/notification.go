// Package notification reads GitHub conversations to determine FYI eligibility and confirm receipts.
package notification

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
)

const authorLogin = "clwsgruk"

// FYIBody formats the mention used when posting and verifying a notification.
func FYIBody(recipient string) string {
	return "FYI @" + recipient
}

// Reader provides read-only access to issue and review conversations.
type Reader interface {
	Get(context.Context, string, any) error
}

// Candidate identifies a newly observed issue or pull request.
type Candidate struct {
	Repository string
	Number     int
	Kind       string
	// RequireOpen rechecks the item's live state immediately before posting.
	RequireOpen bool
}

// Recipient selects the account or team to mention on the candidate.
func (c Candidate) Recipient() string {
	owner, _, _ := strings.Cut(c.Repository, "/")
	if strings.EqualFold(owner, "snapcrafters") {
		return "snapcrafters/reviewers"
	}

	return operation.OperatorActor
}

// ObservedFYI verifies the exact comment body, author and time on a candidate
// after an uncertain submission. It only reads the target.
func ObservedFYI(ctx context.Context, github Reader, candidate Candidate, after time.Time) (bool, error) {
	endpoint := fmt.Sprintf("repos/%s/issues/%d/comments", candidate.Repository, candidate.Number)

	return scanParticipation(ctx, endpoint, func(path string) (int, bool, error) {
		var comments []participationComment
		if err := github.Get(ctx, path, &comments); err != nil {
			return 0, false, err
		}

		for _, item := range comments {
			if strings.EqualFold(item.User.Login, authorLogin) && item.Body == FYIBody(candidate.Recipient()) && !item.CreatedAt.IsZero() && !item.CreatedAt.Before(after.Truncate(time.Second)) {
				return len(comments), true, nil
			}
		}

		return len(comments), false, nil
	})
}
