package repair

import (
	"context"
	"slices"
	"testing"

	"github.com/clwsgruk/snapforge/internal/agent"
)

type repairRunner struct {
	result agent.Result
}

func (r repairRunner) Run(context.Context, agent.RunInput) (agent.Result, error) {
	return r.result, nil
}

func TestAgentRemediatorPreservesPublicationPlan(t *testing.T) {
	want := agent.Result{
		PRTitle:      "fix(webkitgtk): guard disabled logging",
		IssueSummary: "Logging is disabled.", HowToTest: "Build without logging.",
		Commits: []agent.Commit{
			{Subject: "fix(webkitgtk): guard disabled logging", Body: "Skip an unavailable logging channel.", Paths: []string{"snapcraft.yaml"}},
			{Subject: "ci: remove unsupported trigger filter", Body: "Fix a separate actionlint error.", Paths: []string{".github/workflows/release.yml"}},
		},
	}
	r := AgentRemediator{Runner: repairRunner{result: want}}

	got, err := r.Remediate(t.Context(), Input{})
	if err != nil || got.PRTitle != want.PRTitle || got.IssueSummary != want.IssueSummary || got.HowToTest != want.HowToTest ||
		!slices.EqualFunc(got.Commits, want.Commits, func(a, b agent.Commit) bool {
			return a.Subject == b.Subject && a.Body == b.Body && slices.Equal(a.Paths, b.Paths)
		}) {
		t.Fatalf("result=%+v error=%v", got, err)
	}
}

func TestAgentRemediatorRejectsInvalidPRTitle(t *testing.T) {
	for _, title := range []string{"Release workflow failed", "fix: guard logging\nextra", "fix: "} {
		r := AgentRemediator{Runner: repairRunner{result: agent.Result{PRTitle: title}}}

		_, remediateErr := r.Remediate(t.Context(), Input{})
		if remediateErr == nil {
			t.Fatalf("accepted invalid PR title %q", title)
		}
	}
}
