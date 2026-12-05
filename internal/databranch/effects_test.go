package databranch

import (
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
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

func TestTimeoutConclusionRequiresABoundRerun(t *testing.T) {
	_, dashboard := readDashboardFixture(t)
	action := &dashboard.PendingActions[0]

	hegel.Test(t, func(ht *hegel.T) {
		invalid := hegel.Draw(ht, hegel.Filter(hegel.Text(), func(s string) bool { return s != "" && s != "cancelled" && s != "timed_out" }))
		for _, conclusion := range []string{"cancelled", "timed_out", invalid} {
			action.Kind = "rerun"

			action.Effect = &EffectBinding{
				TimeoutConclusion: conclusion, HeadSHA: strings.Repeat("a", 40),
				Run: &operation.EffectTargetRun{Repository: action.Repository, ID: 42, Attempt: 1},
			}
			if err := dashboard.Validate(); (err == nil) != (conclusion != invalid) {
				ht.Fatalf("timeout conclusion %q: %v", conclusion, err)
			}

			action.Kind = "cancel"

			if err := dashboard.Validate(); err == nil {
				ht.Fatal("accepted a timeout exception on a cancellation")
			}

			action.Kind = "rerun"
			action.Effect.Run, action.Effect.HeadSHA = nil, ""

			if err := dashboard.Validate(); err == nil {
				ht.Fatal("accepted a timeout exception without a run")
			}
		}
	})
}
