package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/ledger"
	"github.com/clwsgruk/snapforge/internal/operation"
)

type classifySetupTest struct {
	name             string
	imageBuild       string
	credential       string
	credentialStatus string
	outcome          operation.Outcome
}

func TestClassifyCommandReportsTypedSetupOutcome(t *testing.T) {
	for _, test := range []classifySetupTest{
		{name: "image build failed", imageBuild: "failure", credential: "skipped", outcome: operation.OutcomeWorkerError},
		{name: "credential runner unavailable", imageBuild: "success", credential: "failure", outcome: operation.OutcomeWorkerError},
		{name: "provider key missing", imageBuild: "success", credential: "success", credentialStatus: "missing", outcome: operation.OutcomeProviderKeyMissing},
		{name: "incomplete success", imageBuild: "success", credential: "success"},
		{name: "invalid outcome", imageBuild: "unexpected", credential: "skipped"},
	} {
		t.Run(test.name, func(t *testing.T) {
			testClassifySetupOutcome(t, test)
		})
	}
}

func testClassifySetupOutcome(t *testing.T, test classifySetupTest) {
	t.Helper()
	t.Setenv("GITHUB_REPOSITORY", "clwsgruk/snapforge")
	t.Setenv("GITHUB_RUN_ID", "42")
	t.Setenv("GITHUB_RUN_ATTEMPT", "1")

	root := t.TempDir()
	output := filepath.Join(root, "public", "envelope.json")
	outputs := filepath.Join(root, "github-output")
	t.Setenv("GITHUB_OUTPUT", outputs)

	client, claim := classificationWorkerFixture(t)

	command := newRootCommandWithDependencies(testWorkerDependencies(client, nil))
	command.SetArgs([]string{
		"classify", "claimed", "--operation-id", claim.ID, "--work-dir", root,
		"--agent-image-outcome", test.imageBuild, "--agent-credential-outcome", test.credential,
		"--agent-credential-status", test.credentialStatus,
	})

	var diagnostics strings.Builder
	command.SetErr(&diagnostics)

	err := command.ExecuteContext(t.Context())
	if test.outcome == "" {
		if err == nil {
			t.Fatal("classification accepted an invalid setup outcome")
		}

		if _, err := os.Stat(outputs); !os.IsNotExist(err) {
			t.Fatalf("invalid setup produced GitHub outputs: %v", err)
		}

		return
	}

	if err != nil {
		t.Fatalf("classification command: %v", err)
	}

	if test.outcome == operation.OutcomeWorkerError &&
		diagnostics.String() != "Classification worker failed at stage agent-setup\n" {
		t.Fatalf("setup diagnostic = %q", diagnostics.String())
	}

	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatalf("read envelope: %v", err)
	}

	envelope, err := operation.Decode(data)
	if err != nil || envelope.Outcome != test.outcome || envelope.EventID != operation.RequestEventID(operation.KindClassify, claim.ID, claim.Owner.Run) || envelope.Run.Attempt != 1 {
		t.Fatalf("envelope = %+v, want %s, error = %v", envelope, test.outcome, err)
	}

	coordinates, err := os.ReadFile(outputs)
	if err != nil || !strings.Contains(string(coordinates), "event-id="+envelope.EventID+"\n") ||
		!strings.Contains(string(coordinates), "payload-digest="+operation.PayloadDigest(data)+"\n") {
		t.Fatalf("GitHub outputs = %q, %v", coordinates, err)
	}
}

const classificationFixtureSHA = "0123456789abcdef0123456789abcdef01234567"

var errClassificationFixture = errors.New("unexpected classification fixture request")

type classificationFixtureClient struct {
	workerGitHub
	encoded []byte
}

func (c classificationFixtureClient) Get(_ context.Context, path string, response any) error {
	switch path {
	case "repos/clwsgruk/snapforge/git/ref/heads/data":
		return json.Unmarshal([]byte(`{"object":{"type":"commit","sha":"`+classificationFixtureSHA+`"}}`), response)
	case "repos/clwsgruk/snapforge/commits/" + classificationFixtureSHA:
		return json.Unmarshal([]byte(`{
			"sha":"`+classificationFixtureSHA+`",
			"commit":{
				"author":{"email":"363120791+snapforge-publisher[bot]@users.noreply.github.com"},
				"committer":{"email":"noreply@github.com"},
				"verification":{"verified":true}
			},
			"author":{"id":363120791,"login":"snapforge-publisher[bot]","type":"Bot"},
			"committer":{"id":19864447,"login":"web-flow","type":"User"}
		}`), response)
	default:
		return fmt.Errorf("%w: %q", errClassificationFixture, path)
	}
}

func (c classificationFixtureClient) RawContents(_ context.Context, repository, path, ref string) ([]byte, error) {
	if repository != "clwsgruk/snapforge" || path != "dashboard.json" || ref != classificationFixtureSHA {
		return nil, fmt.Errorf("%w: %s/%s at %s", errClassificationFixture, repository, path, ref)
	}

	return c.encoded, nil
}

func classificationWorkerFixture(t *testing.T) (classificationFixtureClient, databranch.Operation) {
	t.Helper()

	now := time.Unix(1_800_000_000, 0).UTC()
	subject := operation.Subject{Repository: "snapcrafters/example", FindingID: "finding-example"}
	source := &operation.ClassificationSource{
		FindingID: subject.FindingID, ObservationRef: "scan:fixture", ObservedAt: now,
		AssessmentID: "classification-fixture", PolicyRevision: operation.ClassificationPolicyRevision,
		RunID: 52, RunAttempt: 1, HeadSHA: strings.Repeat("a", 40), WorkflowPath: ".github/workflows/release.yml",
		EvidenceDigest: operation.PayloadDigest([]byte("fixture")),
	}
	run := operation.Run{Repository: "clwsgruk/snapforge", Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1}
	claim := databranch.Operation{
		ID: source.ClassificationID(subject.Repository), Subject: subject, Kind: operation.KindClassify, Status: operation.StatusPending,
		ClassificationSource: source, CreatedAt: now, UpdatedAt: now, Phases: []databranch.Phase{},
		Owner: &operation.ClaimOwner{Run: run, Ref: "refs/heads/main"},
	}
	dashboard := ledger.EmptyDashboard("test", now)
	dashboard.Operations = []databranch.Operation{claim}

	encoded, err := dashboard.Encode()
	if err != nil {
		t.Fatal(err)
	}

	return classificationFixtureClient{encoded: encoded}, claim
}
