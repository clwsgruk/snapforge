package triage

import (
	"context"
	"slices"
	"testing"

	"github.com/clwsgruk/snapforge/internal/observation"
)

func TestGitFetchEOFRequiresContinuousCloneFailure(t *testing.T) {
	lines := []string{
		"2026-09-18T14:30:12.2088649Z Cloning into 'snapcraft-android-studio-canary-481de4b1877f8aafedf0056a6da2d762'...",
		"2026-09-18T14:30:12.2089104Z fatal: early EOF",
		"2026-09-18T14:30:12.2089364Z fatal: fetch-pack: invalid index-pack output",
	}

	for _, tc := range []struct {
		name string
		edit func(*Input)
		want bool
	}{
		{name: "Android Studio clone", want: true},
		{name: "missing EOF", edit: func(in *Input) { in.Lines[1] = "progress" }},
		{name: "missing clone", edit: func(in *Input) { in.Lines[0] = "progress" }},
		{name: "missing index failure", edit: func(in *Input) { in.Lines[2] = "progress" }},
		{name: "quoted EOF", edit: func(in *Input) { in.Lines[1] = "echo fatal: early EOF" }},
		{name: "omitted interval", edit: func(in *Input) { in.LineSources[2].Line += 5 }},
		{name: "new operation", edit: func(in *Input) { in.LineSources[2].Segment++ }},
		{name: "unknown provenance", edit: func(in *Input) { in.EvidenceVersion = 0 }},
		{name: "successful clone", edit: func(in *Input) {
			in.Lines = append(in.Lines[:1], "##[end-action conclusion=success]", in.Lines[1], in.Lines[2])
			in.LineSources = contiguousSources(in.Lines)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := Input{
				Finding:         observation.Finding{Repository: "snapcrafters/android-studio-canary"},
				Lines:           slices.Clone(lines),
				EvidenceVersion: EvidenceVersion,
				LineSources:     contiguousSources(lines),
			}
			if tc.edit != nil {
				tc.edit(&input)
			}

			if !tc.want {
				match, err := (gitFetchEOFClassifier{}).Classify(t.Context(), input)
				if err != nil || match.Matched {
					t.Fatalf("match=%+v, err=%v", match, err)
				}

				return
			}

			result, matches, err := New(Registry(), classifierFunc(func(context.Context, Input) (Signal, error) {
				t.Fatal("deterministic clone failure invoked agent")

				return Signal{}, nil
			})).classifySingleJob(t.Context(), input)
			if err != nil || result.ClassifierID != "git-fetch-eof" || !result.Authoritative ||
				result.Disposition != observation.Transient || result.Recovery != RecoveryOrdinary || len(result.Validation) != 0 ||
				!slices.Equal(result.Constraints, []RecoveryPolicy{RecoveryOrdinary}) || !slices.Equal(matchIDs(matches), []string{"git-fetch-eof"}) {
				t.Fatalf("result=%+v, err=%v", result, err)
			}
		})
	}
}
