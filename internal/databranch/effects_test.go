package databranch

import (
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestEffectBindingRejectsInvalidTargets(t *testing.T) {
	_, dashboard := readDashboardFixture(t)

	action := &dashboard.PendingActions[0]
	for _, tc := range []struct {
		name   string
		mutate func(*EffectBinding)
	}{
		{"different repository", func(b *EffectBinding) { b.Run.Repository = "other/repository" }},
		{"zero attempt", func(b *EffectBinding) { b.Run.Attempt = 0 }},
		{"malformed head", func(b *EffectBinding) { b.HeadSHA = "not-a-sha" }},
		{"unknown issue kind", func(b *EffectBinding) { b.IssueKind = "unknown" }},
		{"missing issue number", func(b *EffectBinding) { b.IssueNumber = 0 }},
	} {
		action.Effect = &EffectBinding{
			Run: &operation.EffectTargetRun{Repository: action.Repository, ID: 42, Attempt: 1}, HeadSHA: strings.Repeat("a", 40),
			IssueNumber: 7, IssueKind: "issue",
		}

		if err := dashboard.Validate(); err != nil {
			t.Fatalf("valid effect binding was rejected: %v", err)
		}

		tc.mutate(action.Effect)

		if err := dashboard.Validate(); err == nil {
			t.Errorf("%s: invalid effect binding was accepted", tc.name)
		}
	}
}
