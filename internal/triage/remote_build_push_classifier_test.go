package triage

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/observation"
)

const ruffPushFailure = "Git operation failed with: Could not push 'HEAD' to '***git.launchpad.net/~snapcrafters-bot/snapcrafters-bot-craft-remote-build/+git/snapcraft-ruff-5c78f158adcefe88f2b3b768c7f6efda' with refspec 'refs/heads/candidate:refs/heads/main' for the git repository in '/home/runner/.cache/snapcraft/remote-build/snapcraft-ruff-5c78f158adcefe88f2b3b768c7f6efda/repo'."

func TestRemoteBuildPushFailure(t *testing.T) {
	for _, tc := range []struct {
		name       string
		diagnostic string
		want       bool
	}{
		{name: "masked Launchpad URL", diagnostic: ruffPushFailure, want: true},
		{name: "unmasked URL", diagnostic: strings.ReplaceAll(ruffPushFailure, "***git", "https://git"), want: true},
		{name: "timestamp", diagnostic: "2026-09-18T14:24:13.6599715Z " + ruffPushFailure, want: true},
		{name: "ordinary repository", diagnostic: strings.ReplaceAll(ruffPushFailure, "snapcrafters-bot-craft-remote-build/+git/snapcraft-ruff", "ruff/+git/ruff")},
		{name: "other host", diagnostic: strings.ReplaceAll(ruffPushFailure, "git.launchpad.net", "github.com")},
		{name: "lookalike host", diagnostic: strings.ReplaceAll(ruffPushFailure, "git.launchpad.net/", "git.launchpad.net.example.org/")},
		{name: "local source checkout", diagnostic: strings.ReplaceAll(ruffPushFailure, "/.cache/snapcraft/remote-build/", "/work/")},
		{name: "quoted message", diagnostic: "echo \"" + ruffPushFailure + "\""},
		{name: "generic push failure", diagnostic: "Git operation failed with: Could not push 'HEAD' to Launchpad."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := Input{
				Finding: observation.Finding{Repository: "snapcrafters/ruff"},
				Lines:   []string{tc.diagnostic, "Could not find snap artefact 'ruff_0.16.8_riscv64.snap'"},
			}
			if !tc.want {
				match, err := (remoteBuildPushClassifier{}).Classify(t.Context(), input)
				if err != nil || match.Matched {
					t.Fatalf("match=%+v, err=%v", match, err)
				}

				return
			}

			result, matches, err := New(Registry(), classifierFunc(func(context.Context, Input) (Signal, error) {
				t.Fatal("deterministic push failure invoked agent")

				return Signal{}, nil
			})).classifySingleJob(t.Context(), input)
			if err != nil || result.ClassifierID != "remote-build-push" || !result.Authoritative ||
				result.Disposition != observation.Transient || result.Recovery != RecoveryOrdinary || len(result.Validation) != 0 ||
				!slices.Equal(result.Constraints, []RecoveryPolicy{RecoveryOrdinary}) || !slices.Equal(matchIDs(matches), []string{"remote-build-push"}) {
				t.Fatalf("result=%+v, err=%v", result, err)
			}
		})
	}
}
