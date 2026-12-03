package scan

import (
	"context"
	"strconv"
	"time"

	"github.com/clwsgruk/snapforge/internal/notification"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// observeFYI publishes only positive eligibility. Missing or unreadable
// participation evidence leaves the issue or PR visible with no proposed FYI.
func (s *Service) observeFYI(ctx context.Context, repository, kind string, items []any, now time.Time) {
	for _, value := range items {
		item, ok := value.(map[string]any)
		if !ok {
			continue
		}

		delete(item, "fyi_eligible")

		created, err := time.Parse(time.RFC3339, text(item["created_at"]))
		if err != nil || now.Before(created.Add(operation.FYICooldown)) {
			continue
		}

		number, err := strconv.Atoi(text(item["number"]))
		if err != nil || number <= 0 {
			continue
		}

		candidate := notification.Candidate{
			Repository: repository, Number: number, Kind: kind, RequireOpen: true,
		}

		eligible, err := notification.Eligible(ctx, s.github, candidate, candidate.Recipient(), now)
		if err == nil && eligible {
			item["fyi_eligible"] = true
		}
	}
}
