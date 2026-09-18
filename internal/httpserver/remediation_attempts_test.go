package httpserver

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/artifact"
	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/validation"
	"github.com/clwsgruk/snapforge/internal/state"
)

type remediationFixture struct {
	handler *Handler
	owner   execution.Detail
	store   *artifact.Store
	patch   artifact.Record
}

func newRemediationFixture(t *testing.T) remediationFixture {
	t.Helper()

	metadata, err := state.New(t.TempDir())
	if err != nil {
		t.Fatalf("create metadata store: %v", err)
	}

	t.Cleanup(func() {
		closeErr := metadata.Close()
		if closeErr != nil {
			t.Errorf("close metadata store: %v", closeErr)
		}
	})

	store, err := artifact.New(filepath.Join(t.TempDir(), "artifacts"), metadata, artifact.DefaultCapacity)
	if err != nil {
		t.Fatalf("create artifact store: %v", err)
	}

	put := func(kind, content string) artifact.Record {
		t.Helper()

		record, err := store.Put(t.Context(), artifact.Record{ExecutionID: "classification", Repository: "snapcrafters/example", Kind: kind}, strings.NewReader(content), 1<<20)
		if err != nil {
			t.Fatalf("persist %s artifact: %v", kind, err)
		}

		return record
	}
	encode := func(value any) json.RawMessage {
		t.Helper()

		data, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("encode fixture output: %v", err)
		}

		return data
	}
	patch := put("patch", "same patch in both attempts")
	log1 := put("agent-log", `{"summary":"First repair","disposition":"change-proposed"}`)
	log2 := put("agent-log", `{"summary":"Final repair","disposition":"change-proposed"}`)
	emptyLog := put("validation-log", "")
	buildLog := put("validation-log", "build passed")
	manifest := func(status string) artifact.Record {
		return put("validation", string(encode([]validation.Result{{ValidatorID: "workflow", Status: status, Commands: []validation.CommandResult{{Name: "syntax", LogPath: emptyLog.Reference}, {Name: "build", LogPath: buildLog.Reference}}}})))
	}
	owner := execution.Detail{Projection: execution.Projection{ID: "repair", Kind: "remediation", Repository: "snapcrafters/example", Status: "succeeded", Outcome: "pull-request-submitted"}, Steps: []execution.StepProjection{
		{ID: 4, Name: "persist-validation-2", Output: encode(manifest("passed"))},
		{ID: 3, Name: "persist-agent-artifacts-2", Output: encode(map[string]artifact.Record{"Patch": patch, "Log": log2})},
		{ID: 1, Name: "persist-agent-artifacts-1", Output: encode(map[string]artifact.Record{"Patch": patch, "Log": log1})},
		{ID: 2, Name: "persist-validation-1", Output: encode(manifest("failed"))},
	}}
	control := &fakeControl{details: map[string]execution.Detail{owner.ID: owner}}
	h := &Handler{executions: control, artifacts: store}

	return remediationFixture{handler: h, owner: owner, store: store, patch: patch}
}

func encodeRemediationFixture(t *testing.T, value any) json.RawMessage {
	t.Helper()

	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("encode fixture: %v", err)
	}

	return data
}

func TestRemediationAttemptsPreserveProvenanceAndValidation(t *testing.T) {
	fixture := newRemediationFixture(t)
	h, owner := fixture.handler, fixture.owner

	runs := h.remediationRuns(t.Context(), owner)
	if len(runs) != 1 || len(runs[0].Attempts) != 2 {
		t.Fatalf("runs = %+v", runs)
	}

	first, last := runs[0].Attempts[0], runs[0].Attempts[1]
	if first.Number != 1 || last.Number != 2 || first.Status != "failed" || last.Status != "passed" {
		t.Fatalf("attempt ordering/status: %+v", runs[0].Attempts)
	}

	if len(first.Artifacts) < 2 || len(last.Artifacts) < 2 {
		t.Fatalf("artifact counts = %d/%d, want at least patch and agent log per attempt", len(first.Artifacts), len(last.Artifacts))
	}

	if first.Artifacts[0].Digest != last.Artifacts[0].Digest {
		t.Fatal("identical patch lost its per-attempt membership")
	}

	if first.Artifacts[1].Summary != "First repair" || last.Artifacts[1].Summary != "Final repair" {
		t.Fatal("agent summaries crossed attempts")
	}

	if len(last.Validation) != 1 || len(last.Validation[0].Logs) != 2 || last.Validation[0].Logs[0].Size != 0 {
		t.Fatalf("command log association = %+v", last.Validation)
	}

	if strings.Contains(string(encodeRemediationFixture(t, runs)), artifactReferencePrefix) {
		t.Fatal("response leaked internal artifact references")
	}
}

func TestRemediationActiveAttemptHasNoArtifacts(t *testing.T) {
	fixture := newRemediationFixture(t)
	h, owner := fixture.handler, fixture.owner
	control := h.executions.(*fakeControl)

	// A newer agent can be active before it has any artifacts. Its runtime
	// retry count is unrelated to its remediation attempt number.
	child := execution.Detail{Projection: execution.Projection{ID: "agent:repair:3", ParentID: owner.ID, Kind: "agent-remediation", Repository: owner.Repository, Status: "running", Attempts: 7}}
	control.details[child.ID] = child
	owner.Steps = append(owner.Steps, execution.StepProjection{ID: 5, ChildExecutionID: child.ID})
	control.details[owner.ID] = owner

	runs := h.remediationRuns(t.Context(), child)
	if len(runs) != 1 {
		t.Fatalf("run count = %d, want 1", len(runs))
	}

	if len(runs[0].Attempts) != 3 || runs[0].Attempts[2].Number != 3 || runs[0].Attempts[2].Status != "agent-running" || len(runs[0].Attempts[2].Artifacts) != 0 {
		t.Fatalf("active attempt = %+v", runs)
	}
}

func TestRemediationSharedManifestPreservesReferenceMembership(t *testing.T) {
	fixture := newRemediationFixture(t)
	h, owner := fixture.handler, fixture.owner

	// Content-addressed metadata retains the first repository that wrote a
	// blob. The persisted reference, not that metadata, establishes membership.
	other := owner

	other.Repository = "snapcrafters/another"
	if got := h.remediationAttempts(t.Context(), other); len(got) != 2 || got[1].Status != "passed" {
		t.Fatalf("shared validation manifest = %+v", got)
	}
}

func TestRemediationMalformedManifestCannotEstablishSuccess(t *testing.T) {
	fixture := newRemediationFixture(t)
	h, owner := fixture.handler, fixture.owner

	malformed, err := fixture.store.Put(t.Context(), artifact.Record{ExecutionID: "classification", Repository: "snapcrafters/example", Kind: "validation"}, strings.NewReader("not json"), 1<<20)
	if err != nil {
		t.Fatalf("persist malformed manifest: %v", err)
	}

	// A successful orchestration does not establish validation success when
	// its persisted validation manifest is absent or malformed.
	owner.Steps = []execution.StepProjection{{Name: "persist-agent-artifacts-1", Output: encodeRemediationFixture(t, map[string]artifact.Record{"Patch": fixture.patch})}, {Name: "persist-validation-1", Output: encodeRemediationFixture(t, malformed)}}

	attempts := h.remediationAttempts(t.Context(), owner)
	if len(attempts) != 1 {
		t.Fatalf("attempt count = %d, want 1", len(attempts))
	}

	if attempts[0].Status != "unknown" {
		t.Errorf("missing evidence status = %q, want unknown", attempts[0].Status)
	}
}

func TestRemediationRollupRequiresMatchingExecutionTree(t *testing.T) {
	fixture := newRemediationFixture(t)
	h, owner := fixture.handler, fixture.owner
	control := h.executions.(*fakeControl)

	// Root roll-ups must reject a reused child from another execution tree.
	control.details[owner.ID] = owner

	root := execution.Detail{Projection: execution.Projection{ID: "new-root"}, Steps: []execution.StepProjection{{ChildExecutionID: owner.ID}}}
	if got := h.remediationRuns(t.Context(), root); len(got) != 0 {
		t.Fatalf("included unrelated remediation: %+v", got)
	}

	owner.ParentID = root.ID
	control.details[owner.ID] = owner

	if got := h.remediationRuns(t.Context(), root); len(got) != 1 {
		t.Fatalf("omitted bound remediation: %+v", got)
	}
}

func TestAttemptNumberRejectsUnnumberedAndInvalidSteps(t *testing.T) {
	for _, name := range []string{"persist-artifacts", "persist-validation-0", "persist-validation--1", "persist-validation-bad"} {
		if got := attemptNumber(name); got != 0 {
			t.Errorf("attemptNumber(%q) = %d", name, got)
		}
	}
}
