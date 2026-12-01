package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/ledger"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

const (
	producerRepository = "owner/controller"
	producerSHA        = "0123456789abcdef0123456789abcdef01234567"
	producerEvent      = "evt-apply-42-3"
)

type producerFixture struct {
	workerGitHub
	t         *testing.T
	verified  bool
	wantRead  bool
	payload   []byte
	readErr   error
	refReads  int
	auditRead bool
}

func (pf *producerFixture) Get(_ context.Context, path string, response any) error {
	switch path {
	case "repos/" + producerRepository + "/git/ref/heads/data":
		pf.refReads++

		sha := producerSHA
		if pf.refReads > 1 {
			sha = strings.Repeat("a", 40)
		}

		return json.Unmarshal([]byte(`{"object":{"type":"commit","sha":"`+sha+`"}}`), response)
	case "repos/" + producerRepository + "/commits/" + producerSHA:
		data := `{
			"sha":"` + producerSHA + `",
			"commit":{
				"author":{"email":"363120791+snapforge-publisher[bot]@users.noreply.github.com"},
				"committer":{"email":"noreply@github.com"},
				"verification":{"verified":true}
			},
			"author":{"id":363120791,"login":"snapforge-publisher[bot]","type":"Bot"},
			"committer":{"id":19864447,"login":"web-flow","type":"User"}
		}`
		if !pf.verified {
			data = strings.Replace(data, `"verified":true`, `"verified":false`, 1)
		}

		return json.Unmarshal([]byte(data), response)
	default:
		pf.t.Fatalf("unexpected metadata request %s", path)

		return nil
	}
}

func (pf *producerFixture) RawContents(_ context.Context, repo, path, ref string) ([]byte, error) {
	pf.t.Helper()

	if !pf.wantRead || repo != producerRepository || path != "audit/index/"+producerEvent+".json" || ref != producerSHA {
		pf.t.Fatalf("unexpected audit read at %s/%s ref %s", repo, path, ref)
	}

	pf.auditRead = true

	return pf.payload, pf.readErr
}

func TestStateConfirmProducer(t *testing.T) {
	tests := []struct {
		name       string
		edit       func(*ledger.AuditRecord)
		readErr    error
		unverified bool
		outcome    string
	}{
		{name: "accepted reusable apply receipt from an earlier run attempt"},
		{name: "ignored transition", edit: func(r *ledger.AuditRecord) { r.Accepted = false }, outcome: "not an accepted receipt"},
		{name: "different controller", edit: func(r *ledger.AuditRecord) { r.Entry.Run.Repository = "other/controller" }, outcome: "not an accepted receipt"},
		{name: "different run", edit: func(r *ledger.AuditRecord) { r.Entry.Run.ID++ }, outcome: "not an accepted receipt"},
		{name: "different attempt", edit: func(r *ledger.AuditRecord) { r.Entry.Run.Attempt++ }, outcome: "not an accepted receipt"},
		{name: "different event", edit: func(r *ledger.AuditRecord) {
			r.EventID, r.Entry.EventID = "evt-different", "evt-different"
		}, outcome: "not an accepted receipt"},
		{name: "missing", readErr: os.ErrNotExist, outcome: "read audit receipt"},
		{name: "malformed", edit: func(r *ledger.AuditRecord) { r.PayloadDigest = "" }, outcome: "decode audit receipt"},
		{name: "untrusted revision", unverified: true, outcome: "untrusted data-branch head"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			checkProducerReceipt(t, tc.edit, tc.readErr, tc.unverified, tc.outcome)
		})
	}
}

func checkProducerReceipt(t *testing.T, edit func(*ledger.AuditRecord), readErr error, unverified bool, outcome string) {
	t.Helper()
	t.Setenv("GITHUB_REPOSITORY", producerRepository)
	t.Setenv("GITHUB_RUN_ATTEMPT", "4")
	t.Setenv("GITHUB_TOKEN", "ordinary-workflow-token")
	t.Setenv("SNAPFORGE_PUBLISHER_TOKEN", "app-token")
	output := filepath.Join(t.TempDir(), "github-output")
	t.Setenv("GITHUB_OUTPUT", output)

	record := ledger.AuditRecord{
		SchemaVersion: ledger.RecordSchemaVersion, EventID: producerEvent, Accepted: true,
		PayloadDigest: "sha256:" + strings.Repeat("a", 64),
		Entry: snapshot.AuditEntry{EventID: producerEvent, Run: &operation.Run{
			Repository: producerRepository, Workflow: "apply.yml", ID: 42, Attempt: 3,
		}},
	}
	if edit != nil {
		edit(&record)
	}

	payload, err := json.Marshal(record)
	if err != nil {
		t.Fatalf("encode fixture audit record: %v", err)
	}

	fixture := &producerFixture{
		t: t, verified: !unverified, wantRead: !unverified, payload: payload, readErr: readErr,
	}
	dependencies := workerDependencies{newGitHub: func(options github.Options) (workerGitHub, error) {
		if options.AuthToken != "app-token" {
			t.Fatalf("producer confirmation used an unexpected token source")
		}

		return fixture, nil
	}}
	command := newRootCommandWithDependencies(dependencies)
	command.SetArgs([]string{"state", "confirm", "--event-id", producerEvent, "--producer-run-id", "42", "--producer-run-attempt", "3"})
	command.SetOut(io.Discard)
	command.SetErr(io.Discard)

	err = command.ExecuteContext(t.Context())

	data, readOutputErr := os.ReadFile(output)
	if outcome != "" {
		if err == nil || !strings.Contains(err.Error(), outcome) || !errors.Is(readOutputErr, os.ErrNotExist) {
			t.Fatalf("command error = %v, output = %q (%v), want %q without output", err, data, readOutputErr, outcome)
		}
	} else if err != nil || readOutputErr != nil || string(data) != "confirmed-event-id="+producerEvent+"\n" {
		t.Fatalf("command error = %v, output = %q (%v)", err, data, readOutputErr)
	}

	if fixture.refReads != 1 || fixture.auditRead == unverified {
		t.Fatalf("data ref was read %d times, audit read %t (unverified %t)", fixture.refReads, fixture.auditRead, unverified)
	}
}

func TestStateConfirmRequiresPublisherToken(t *testing.T) {
	t.Setenv("GITHUB_REPOSITORY", producerRepository)
	t.Setenv("GITHUB_TOKEN", "ordinary-workflow-token")
	t.Setenv("SNAPFORGE_PUBLISHER_TOKEN", "")

	command := newRootCommandWithDependencies(workerDependencies{newGitHub: func(github.Options) (workerGitHub, error) {
		t.Fatal("producer confirmation consulted GitHub without the publisher token")

		return nil, nil
	}})
	command.SetArgs([]string{"state", "confirm", "--event-id", producerEvent, "--producer-run-id", "42", "--producer-run-attempt", "3"})

	if err := command.ExecuteContext(t.Context()); !errors.Is(err, errPublisherToken) {
		t.Fatalf("command error = %v, want publisher token error", err)
	}
}
