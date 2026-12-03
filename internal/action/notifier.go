package action

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/notification"
)

var errMissingNotificationDependencies = errors.New("GitHub and notification login are required")

// notifier adds a one-time FYI after the cooldown when observable participation is absent.
type notifier struct {
	github GitHub
	login  string
	now    func() time.Time
}

// newNotifier returns a GitHub notifier for login, ignoring surrounding whitespace, case,
// and one optional leading @. Callers provide a valid GitHub username.
func newNotifier(github GitHub, login string) (*notifier, error) {
	login = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(login), "@"))

	if github == nil || login == "" {
		return nil, errMissingNotificationDependencies
	}

	return &notifier{github: github, login: login, now: time.Now}, nil
}

// postFYI comments when the candidate is old enough and the target user has no observable participation.
func (n *notifier) postFYI(ctx context.Context, candidate notification.Candidate) (bool, error) {
	ok, err := notification.Eligible(ctx, n.github, candidate, n.login, n.now())
	if err != nil || !ok {
		return false, err
	}

	endpoint := fmt.Sprintf("repos/%s/issues/%d", candidate.Repository, candidate.Number)

	body := map[string]string{"body": "FYI @" + n.login}

	doErr := n.github.Do(ctx, "POST", endpoint+"/comments", body)
	if doErr != nil {
		return false, fmt.Errorf("write FYI comment: %w", doErr)
	}

	return true, nil
}
