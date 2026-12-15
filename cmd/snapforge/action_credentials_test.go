package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/action"
	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/ledger"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func operatorEffectDashboard(t *testing.T, verb operation.Action) []byte {
	t.Helper()

	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	run := operation.Run{Repository: "clwsgruk/snapforge", Workflow: action.OperatorWorkflow, ID: 42, Attempt: 1}
	subject := operation.Subject{Repository: "snapcrafters/example", FindingID: "finding-one", ActionID: "action-one"}
	binding := operation.PayloadDigest([]byte("bound effect"))
	intent := operation.NewIntent(verb, subject.ActionID, binding, "")
	pending := databranch.PendingAction{
		ID: subject.ActionID, Repository: subject.Repository, FindingID: subject.FindingID, BindingHash: binding,
		State: databranch.ActionApproved, Kind: string(verb), RequestID: "req-one",
	}

	if verb == operation.ActionCancel {
		pending.Effect = &databranch.EffectBinding{
			Run:     &operation.EffectTargetRun{ID: 99, Attempt: 1, Repository: subject.Repository},
			HeadSHA: strings.Repeat("a", 40),
		}
	} else {
		pending.Effect = &databranch.EffectBinding{IssueNumber: 7, IssueKind: "issue"}
	}

	decision := databranch.Operation{
		ID: "op-decision-req-one", Kind: operation.KindDecision, Status: operation.StatusSucceeded,
		Outcome: operation.OutcomeApproved, Subject: subject, RequestID: pending.RequestID, Intent: &intent,
	}
	claim := databranch.Operation{
		ID: "op-apply-req-one", Kind: operation.KindApply, Status: operation.StatusPending,
		Subject: subject, RequestID: pending.RequestID, Intent: &intent, CreatedAt: now, UpdatedAt: now,
		Owner: &operation.ClaimOwner{Run: run, Ref: "refs/heads/main"},
	}
	dashboard := ledger.EmptyDashboard("test", now)
	dashboard.PendingActions = []databranch.PendingAction{pending}
	dashboard.Operations = []databranch.Operation{decision, claim}

	encoded, err := dashboard.Encode()
	if err != nil {
		t.Fatal(err)
	}

	return encoded
}

func trustedOperatorEnvironment(t *testing.T) {
	t.Helper()
	t.Setenv("GITHUB_REPOSITORY", "clwsgruk/snapforge")
	t.Setenv("GITHUB_RUN_ID", "42")
	t.Setenv("GITHUB_RUN_ATTEMPT", "1")
	t.Setenv("GITHUB_EVENT_NAME", "workflow_dispatch")
	t.Setenv("GITHUB_WORKFLOW_REF", "clwsgruk/snapforge/.github/workflows/decision.yml@refs/heads/main")
	t.Setenv("GITHUB_ACTOR", operation.OperatorBot)
	t.Setenv("GITHUB_TRIGGERING_ACTOR", operation.OperatorBot)
	t.Setenv("GITHUB_TOKEN", "controller")
	t.Setenv("GH_TOKEN", "ambient")
	t.Setenv("SNAPFORGE_TARGET_PAT", "staging")
	t.Setenv("SNAPFORGE_ACTION", "approve")
}

var errTargetDenied = errors.New("target credential rejected")

type deniedActionTarget struct {
	readPath string
}

func (f *deniedActionTarget) Get(_ context.Context, path string, _ any) error {
	f.readPath = path

	return errTargetDenied
}

func (*deniedActionTarget) Do(context.Context, string, string, any) error {
	panic("unauthorized target write")
}

func TestActionCommandUsesOnlyTheOwnedClaimsCredential(t *testing.T) {
	trustedOperatorEnvironment(t)

	for _, tc := range []struct {
		verb                    operation.Action
		scope, envKey, readPath string
	}{
		{operation.ActionCancel, "workflow", "SNAPFORGE_WORKFLOW_PAT", "repos/snapcrafters/example/actions/runs/99"},
		{operation.ActionNotify, "contribution", "SNAPFORGE_CONTRIBUTION_PAT", "repos/snapcrafters/example/issues/7"},
	} {
		t.Run(string(tc.verb), func(t *testing.T) {
			t.Setenv("SNAPFORGE_WORKFLOW_PAT", "workflow")
			t.Setenv("SNAPFORGE_CONTRIBUTION_PAT", "contribution")
			dir := t.TempDir()
			output := filepath.Join(dir, "outputs")
			t.Setenv("GITHUB_OUTPUT", output)
			reader := classificationFixtureClient{encoded: operatorEffectDashboard(t, tc.verb)}
			target := &deniedActionTarget{}

			var credentials []string

			deps := testWorkerDependencies(reader, nil)
			deps.newGitHub = func(options github.Options) (workerGitHub, error) {
				credentials = append(credentials, options.AuthToken)

				return reader, nil
			}
			deps.newTarget = func(options github.Options) (action.GitHub, error) {
				credentials = append(credentials, options.AuthToken)

				return target, nil
			}

			err := executeWorkerCommand(t, deps, "action", "credential-scope", "--operation-id", "op-apply-req-one")

			value, readErr := os.ReadFile(output)
			if err != nil || readErr != nil || string(value) != "scope="+tc.scope+"\n" || !slices.Equal(credentials, []string{"controller"}) {
				t.Fatalf("scope output=%q clients=%v, errors=%v, %v", value, credentials, err, readErr)
			}

			credentials = nil
			args := []string{"action", "execute", "--operation-id", "op-apply-req-one", "--work-dir", dir}

			err = executeWorkerCommand(t, deps, args...)
			if !errors.Is(err, errTargetDenied) || !slices.Equal(credentials, []string{"controller", tc.scope}) || target.readPath != tc.readPath {
				t.Fatalf("target refusal: clients=%v, target read=%q, err=%v", credentials, target.readPath, err)
			}

			t.Setenv(tc.envKey, "")

			credentials = nil

			err = executeWorkerCommand(t, deps, args...)
			if err != nil || !slices.Equal(credentials, []string{"controller"}) {
				t.Fatalf("missing scoped credential: clients=%v, err=%v", credentials, err)
			}

			payload, err := os.ReadFile(filepath.Join(dir, "envelope.json"))
			if err != nil {
				t.Fatal(err)
			}

			event, err := operation.Decode(payload)
			if err != nil || event.Outcome != operation.OutcomeSkippedNoWriteCredential || event.Intent.Action != tc.verb {
				t.Fatalf("missing scoped credential result: outcome=%s, err=%v", event.Outcome, err)
			}
		})
	}
}

func TestCredentialScopeRequiresTrustedHeadAndOwnedRun(t *testing.T) {
	trustedOperatorEnvironment(t)

	dashboard := operatorEffectDashboard(t, operation.ActionCancel)
	for _, tc := range []struct {
		name, runID string
		unsigned    bool
	}{
		{"unverified publication", "42", true},
		{"another operator run", "43", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GITHUB_RUN_ID", tc.runID)
			output := filepath.Join(t.TempDir(), "outputs")
			t.Setenv("GITHUB_OUTPUT", output)

			reader := &scanPinReader{unsigned: tc.unsigned}
			reader.files = map[string][]byte{"dashboard.json": dashboard}

			deps := testWorkerDependencies(reader, nil)
			if err := executeWorkerCommand(t, deps, "action", "credential-scope", "--operation-id", "op-apply-req-one"); err == nil {
				t.Fatal("untrusted claim produced scope")
			}

			if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected scope output: %v", err)
			}
		})
	}
}

func TestTargetClientsKeepForkAndWorkflowTokensOutOfPullRequestCLI(t *testing.T) {
	t.Setenv("SNAPFORGE_TARGET_PAT", "fork")
	t.Setenv("SNAPFORGE_WORKFLOW_PAT", "")
	t.Setenv("SNAPFORGE_CONTRIBUTION_PAT", "")

	target := &deniedActionTarget{}

	deps := workerDependencies{newTarget: func(github.Options) (action.GitHub, error) { return target, nil }}
	for _, scope := range []action.CredentialScope{action.WorkflowCredential, action.ContributionCredential} {
		clients, err := actionTarget(deps, scope)
		if err != nil || clients.GitHub != nil || clients.PullRequestCLI.AuthToken != "" {
			t.Fatalf("fork credential reached %s clients", scope)
		}
	}

	t.Setenv("SNAPFORGE_WORKFLOW_PAT", "workflow")
	t.Setenv("SNAPFORGE_CONTRIBUTION_PAT", "contribution")

	for _, tc := range []struct {
		scope       action.CredentialScope
		wantPRToken string
	}{
		{action.WorkflowCredential, ""},
		{action.ContributionCredential, "contribution"},
	} {
		clients, err := actionTarget(deps, tc.scope)
		if err != nil || clients.GitHub != target || clients.PullRequestCLI.AuthToken != tc.wantPRToken {
			t.Fatalf("wrong PR credential for %s", tc.scope)
		}
	}
}
