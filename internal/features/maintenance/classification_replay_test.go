package maintenance

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/state"
)

func TestCollectedClassificationReplay(t *testing.T) {
	for _, fixture := range loadClassificationReplays(t) {
		t.Run(fixture.ID, func(t *testing.T) {
			store := newReplayStore(t)

			input := collectReplayObservation(t, store, fixture.collectionInput())
			if fixture.Legacy {
				input = storeLegacyObservation(t, store, input)
			}

			upsertFindingErr := store.UpsertFinding(t.Context(), input.Finding)
			if upsertFindingErr != nil {
				t.Fatalf("store replay finding: %v", upsertFindingErr)
			}

			agent := &replayClassifier{outputs: fixture.Agent}
			service := &Service{
				store:  store,
				triage: triage.New(triage.Registry(), agent),
			}
			assessment, err := service.classifyFinding(t.Context(), input)

			want := fixture.Expected
			if agent.calls != want.AgentCalls {
				t.Errorf("agent calls = %d, want %d", agent.calls, want.AgentCalls)
			}

			if want.Error != "" {
				if err == nil || !strings.Contains(err.Error(), want.Error) {
					t.Errorf("classification error = %v, want error containing %q", err, want.Error)
				}

				return
			}

			if err != nil {
				t.Fatalf("classify collected evidence: %v", err)
			}

			assertReplayAssessment(t, assessment, want)
			assertPersistedAssessment(t, store, assessment)
		})
	}
}

func assertReplayAssessment(t *testing.T, assessment classificationAssessment, want replayExpectation) {
	t.Helper()

	signal := assessment.Signal
	if signal.ClassifierID != want.Classifier {
		t.Errorf("selected classifier = %q, want %q", signal.ClassifierID, want.Classifier)
	}

	if signal.Disposition != want.Disposition {
		t.Errorf("disposition = %q, want %q", signal.Disposition, want.Disposition)
	}

	if signal.Authoritative != want.Authoritative {
		t.Errorf("authoritative = %t, want %t", signal.Authoritative, want.Authoritative)
	}

	if signal.Recovery != want.Recovery {
		t.Errorf("recovery = %q, want %q", signal.Recovery, want.Recovery)
	}

	if !slices.Equal(signal.Constraints, want.Constraints) {
		t.Errorf("recovery constraints = %v, want %v", signal.Constraints, want.Constraints)
	}

	if !slices.Equal(signal.Validation, want.Validators) {
		t.Errorf("required validators = %v, want %v", signal.Validation, want.Validators)
	}

	matches, excluded := replayJobIdentities(assessment.Jobs)
	if !slices.Equal(matches, want.Matches) {
		t.Errorf("matched rules = %v, want %v", matches, want.Matches)
	}

	if !slices.Equal(excluded, want.Excluded) {
		t.Errorf("excluded jobs = %v, want %v", excluded, want.Excluded)
	}
}

func replayJobIdentities(jobs []triage.JobResult) (matches, excluded []string) {
	for _, job := range jobs {
		if job.ExcludedReason != "" {
			excluded = append(excluded, job.Job.ID)
		}

		for _, match := range job.Matches {
			matches = append(matches, match.ClassifierID)
		}
	}

	slices.Sort(matches)
	slices.Sort(excluded)

	return slices.Compact(matches), excluded
}

func assertPersistedAssessment(t *testing.T, store *state.Store, want classificationAssessment) {
	t.Helper()

	var persisted classificationAssessment

	_, latestDocumentErr := store.LatestDocument(t.Context(), "classification-evidence", &persisted)
	if latestDocumentErr != nil {
		t.Fatalf("reload classification evidence: %v", latestDocumentErr)
	}

	if persisted.PolicyRevision != triage.PolicyRevision {
		t.Errorf("persisted policy revision = %q, want %q", persisted.PolicyRevision, triage.PolicyRevision)
	}

	if !slices.Equal(persisted.Signal.Constraints, want.Signal.Constraints) {
		t.Errorf("persisted constraints = %v, want %v", persisted.Signal.Constraints, want.Signal.Constraints)
	}

	if len(persisted.Jobs) != len(want.Jobs) {
		t.Fatalf("persisted job count = %d, want %d", len(persisted.Jobs), len(want.Jobs))
	}

	for index, job := range persisted.Jobs {
		original := want.Jobs[index]
		if !slices.Equal(job.Job.LineSources, original.Job.LineSources) {
			t.Errorf("job %s lost log provenance during persistence", job.Job.ID)
		}

		if job.ExcludedReason != original.ExcludedReason {
			t.Errorf("job %s lost exclusion reason during persistence", job.Job.ID)
		}
	}
}

func newReplayStore(t *testing.T) *state.Store {
	t.Helper()

	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatalf("open replay state: %v", err)
	}

	t.Cleanup(func() {
		closeErr := store.Close()
		if closeErr != nil {
			t.Errorf("close replay state: %v", closeErr)
		}
	})

	return store
}

// replayClassifier abstains after the supplied responses have been consumed.
// Every case asserts the exact call count, including cases expecting no fallback.
type replayClassifier struct {
	outputs []triage.Signal
	calls   int
}

func (*replayClassifier) ID() string { return "agent:replay" }

func (r *replayClassifier) Classify(context.Context, triage.Input) (triage.Signal, error) {
	index := r.calls

	r.calls++
	if index >= len(r.outputs) {
		return triage.Signal{}, nil
	}

	return r.outputs[index], nil
}
