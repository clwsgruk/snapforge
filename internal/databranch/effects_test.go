package databranch

import (
	"errors"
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
		{"zero run ID", func(b *EffectBinding) { b.Run.ID = 0 }},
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
	run := &operation.EffectTargetRun{Repository: action.Repository, ID: 42, Attempt: 1}

	for _, conclusion := range []string{"cancelled", "timed_out"} {
		action.Kind = "rerun"

		action.Effect = &EffectBinding{TimeoutConclusion: conclusion, Run: run, HeadSHA: strings.Repeat("a", 40)}
		if err := dashboard.Validate(); err != nil {
			t.Fatalf("bound rerun with %q: %v", conclusion, err)
		}

		for _, kind := range []string{"cancel", "notify", "enable-workflow", "approve", "reject", "revise", "scan-now", "retry", "dismiss"} {
			action.Kind = kind

			requireTimeoutError(t, dashboard)
		}

		action.Kind = "rerun"
		action.Effect.Run, action.Effect.HeadSHA = nil, ""

		requireTimeoutError(t, dashboard)
	}
}

func requireTimeoutError(t *testing.T, dashboard Dashboard) {
	t.Helper()

	err := dashboard.Validate()
	if !errors.Is(err, ErrInvalidDashboard) || !strings.Contains(err.Error(), "effect.timeout_conclusion") {
		t.Fatalf("expected a timeout conclusion error, got %v", err)
	}
}

func TestTimeoutConclusionValues(t *testing.T) {
	const repository = "snapcrafters/example"

	run := &operation.EffectTargetRun{Repository: repository, ID: 42, Attempt: 1}
	check := func(t testing.TB, conclusion string, valid bool) {
		t.Helper()

		binding := EffectBinding{TimeoutConclusion: conclusion, Run: run, HeadSHA: strings.Repeat("a", 40)}

		var p problems
		binding.validate(&p, "effect", repository, "rerun")

		if (len(p) == 0) != valid {
			t.Fatalf("timeout conclusion %q: problems %v, want valid=%t", conclusion, p, valid)
		}
	}

	for _, value := range []string{"", "cancelled", "timed_out"} {
		check(t, value, true)
	}

	for _, value := range []string{"canceled", "failure", "CANCELLED", "timed_out "} {
		check(t, value, false)
	}

	hegel.Test(t, func(ht *hegel.T) {
		value := hegel.Draw(ht, hegel.Text())
		check(ht, value, value == "" || value == "cancelled" || value == "timed_out")
	}, hegel.WithTestCases(1000))
}
