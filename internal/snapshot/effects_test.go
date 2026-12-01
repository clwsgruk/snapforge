package snapshot

import (
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/operation"

	"hegel.dev/go/hegel"
)

func TestEffectBindingRejectsInvalidTargets(t *testing.T) {
	_, base := readDashboardFixture(t)

	hegel.Test(t, func(ht *hegel.T) {
		dashboard := base
		dashboard.PendingActions = append([]PendingAction{}, base.PendingActions...)
		action := dashboard.PendingActions[0]
		action.Effect = &EffectBinding{
			Run: &operation.EffectTargetRun{Repository: action.Repository, ID: 42, Attempt: 1}, HeadSHA: strings.Repeat("a", 40),
			IssueNumber: 7, IssueKind: "issue",
		}
		dashboard.PendingActions[0] = action
		mutation := hegel.Draw(ht, hegel.Integers(0, 4))

		switch mutation {
		case 0:
			action.Effect.Run.Repository = "other/repository"
		case 1:
			action.Effect.Run.Attempt = 0
		case 2:
			action.Effect.HeadSHA = "not-a-sha"
		case 3:
			action.Effect.IssueKind = "unknown"
		case 4:
			action.Effect.IssueNumber = 0
		}

		if err := dashboard.Validate(); err == nil {
			ht.Fatalf("effect binding mutation %d was accepted", mutation)
		}
	})
}
