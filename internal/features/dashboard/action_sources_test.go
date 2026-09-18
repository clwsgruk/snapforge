package dashboard

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

type sourceCall struct {
	executionID string
	repository  string
	findingID   string
}

type actionSourceFixture struct {
	sources map[sourceCall]string
	calls   []sourceCall
}

func (*actionSourceFixture) Executions(int) ([]execution.Projection, error) { return nil, nil }
func (p *actionSourceFixture) ActionSourceURL(executionID, repository, findingID string) string {
	call := sourceCall{executionID: executionID, repository: repository, findingID: findingID}
	p.calls = append(p.calls, call)

	return p.sources[call]
}

func TestActionSourcesUseImmutableExecutionIdentity(t *testing.T) {
	pending := harness.ActionItem{
		ID: "pending", State: harness.ActionPending, ExecutionID: "original",
		Repository: "snapcrafters/example", FindingID: "finding",
	}
	noExecution := pending
	noExecution.ExecutionID = ""
	decided := pending
	decided.ID, decided.State = "decided", harness.ActionApproved
	call := sourceCall{executionID: pending.ExecutionID, repository: pending.Repository, findingID: pending.FindingID}
	source := "https://github.com/snapcrafters/example/actions/runs/42/attempts/2"

	for _, tc := range []struct {
		name       string
		provider   ExecutionProvider
		action     harness.ActionItem
		wantSource string
		wantCalls  []sourceCall
	}{
		{name: "provider absent", action: pending},
		{name: "source capability absent", provider: executionFixture{}, action: pending},
		{name: "evidence unavailable", provider: &actionSourceFixture{}, action: pending, wantCalls: []sourceCall{call}},
		{name: "execution ID absent", provider: &actionSourceFixture{}, action: noExecution},
		{
			name: "execution source resolved", action: pending,
			provider:   &actionSourceFixture{sources: map[sourceCall]string{call: source}},
			wantSource: source, wantCalls: []sourceCall{call},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sources := New(repository{}, tc.provider).actionSources([]harness.ActionItem{tc.action, decided})
			if len(sources) != 1 {
				t.Fatalf("source count = %d, want only pending action", len(sources))
			}

			got, ok := sources[pending.ID]
			if !ok {
				t.Fatal("pending action omitted instead of explicitly recording its source")
			}

			if got != tc.wantSource {
				t.Errorf("pending source = %q, want %q", got, tc.wantSource)
			}

			if provider, ok := tc.provider.(*actionSourceFixture); ok {
				if !slices.Equal(provider.calls, tc.wantCalls) {
					t.Errorf("source calls = %+v, want %+v", provider.calls, tc.wantCalls)
				}
			}
		})
	}
}

func TestCurrentPinsSourcesWithoutMutatingRepositoryEvidence(t *testing.T) {
	observed := snapshot.EmptySnapshot()
	originalURL := "https://github.com/snapcrafters/example/actions/runs/42"
	observed.FailedRuns = []snapshot.WorkflowRun{{Repository: "snapcrafters/example", ID: 42, Attempt: 2, URL: originalURL}}
	findings := []harness.Finding{
		{ID: "matching", Kind: "failed-run", Repository: "snapcrafters/example", SourceURL: originalURL},
		{ID: "other repository", Kind: "failed-run", Repository: "other/repository", SourceURL: originalURL},
		{ID: "other kind", Kind: "testing-issue", Repository: "snapcrafters/example", SourceURL: originalURL},
		{ID: "other run", Kind: "failed-run", Repository: "snapcrafters/example", SourceURL: "https://github.com/snapcrafters/example/actions/runs/43"},
	}

	beforeSnapshot, err := json.Marshal(observed)
	if err != nil {
		t.Fatalf("capture observation: %v", err)
	}

	beforeFindings := slices.Clone(findings)
	repo := harnessRepository{repository: repository{snapshot: observed}, findings: findings}

	view, err := New(repo).Current(t.Context())
	if err != nil {
		t.Fatalf("load dashboard: %v", err)
	}

	if len(view.FailedRuns) != 1 || len(view.Findings) != len(findings) {
		t.Fatalf("view shape: %d runs, %d findings", len(view.FailedRuns), len(view.Findings))
	}

	pinned := originalURL + "/attempts/2"
	if view.FailedRuns[0].URL != pinned {
		t.Errorf("failed-run URL = %q, want %q", view.FailedRuns[0].URL, pinned)
	}

	wantFindings := slices.Clone(beforeFindings)

	wantFindings[0].SourceURL = pinned
	if !slices.Equal(view.Findings, wantFindings) {
		t.Errorf("view findings = %+v, want %+v", view.Findings, wantFindings)
	}

	afterSnapshot, err := json.Marshal(observed)
	if err != nil {
		t.Fatalf("capture observation after Current: %v", err)
	}

	if string(afterSnapshot) != string(beforeSnapshot) {
		t.Errorf("original observation changed: got %s, want %s", afterSnapshot, beforeSnapshot)
	}

	if !slices.Equal(findings, beforeFindings) {
		t.Errorf("original findings changed: got %+v, want %+v", findings, beforeFindings)
	}
}
