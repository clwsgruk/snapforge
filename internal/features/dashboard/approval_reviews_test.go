package dashboard

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/harness"
)

var errStorageUnavailable = errors.New("storage unavailable")

type reviewStore struct {
	repository
	proposal harness.Proposal
	err      error
}

func (r reviewStore) Proposal(context.Context, string) (harness.Proposal, error) {
	return r.proposal, r.err
}

func reviewFixture(t *testing.T) (harness.ActionItem, harness.Proposal) {
	t.Helper()

	p := harness.Proposal{
		ID: "proposal", Repository: "snapcrafters/example", FindingID: "finding", ExecutionID: "remediate:1",
		BaseSHA: strings.Repeat("a", 40), StagingCommitSHA: strings.Repeat("b", 40),
		StagingRepository: "operator/renamed-fork", StagingBranch: "maintenance/finding-1",
		PatchHash: "patch", ValidationHash: "validation", Status: harness.ProposalAwaitingApproval,
	}

	payload, err := json.Marshal([]string{p.BaseSHA, p.PatchHash, p.ValidationHash, p.StagingCommitSHA})
	if err != nil {
		t.Fatalf("encode binding: %v", err)
	}

	digest := sha256.Sum256(payload)
	a := harness.ActionItem{
		ID: "approve:proposal", Kind: "remediation-approval", Repository: p.Repository, FindingID: p.FindingID,
		ExecutionID: p.ExecutionID, ProposalID: p.ID, State: harness.ActionPending, BindingHash: hex.EncodeToString(digest[:]),
		Summary: "Fix the release timeout. Validation passed; staged commit " + p.StagingCommitSHA + ". Agent log: artifact://sha256/" + strings.Repeat("c", 64),
	}

	return a, p
}

func TestApprovalReviewUsesBoundCommitsAndExecutionSource(t *testing.T) {
	a, p := reviewFixture(t)
	beforeAction := a
	r := reviewStore{proposal: p}
	source := "https://github.com/snapcrafters/example/actions/runs/42/attempts/2"

	reviews, err := New(r).approvalReviews(t.Context(), []harness.ActionItem{a}, map[string]string{a.ID: source})
	if err != nil {
		t.Fatalf("load approval reviews: %v", err)
	}

	review, ok := reviews[a.ID]
	if !ok {
		t.Fatal("bound approval review absent")
	}

	want := ApprovalReview{
		Summary:           "Fix the release timeout.",
		FailureURL:        source,
		CompareURL:        "https://github.com/snapcrafters/example/compare/" + p.BaseSHA + "..." + p.StagingCommitSHA,
		BranchURL:         "https://github.com/operator/renamed-fork/tree/maintenance%2Ffinding-1",
		BaseCommitURL:     "https://github.com/snapcrafters/example/commit/" + p.BaseSHA,
		StagedCommitURL:   "https://github.com/operator/renamed-fork/commit/" + p.StagingCommitSHA,
		BaseSHA:           p.BaseSHA,
		StagingCommitSHA:  p.StagingCommitSHA,
		StagingRepository: p.StagingRepository,
		StagingBranch:     p.StagingBranch,
	}
	if review != want {
		t.Errorf("review = %+v, want %+v", review, want)
	}

	if a != beforeAction {
		t.Errorf("durable action changed: got %+v, want %+v", a, beforeAction)
	}

	encoded, err := json.Marshal(review)
	if err != nil {
		t.Fatalf("encode review: %v", err)
	}

	if strings.Contains(string(encoded), "artifact://") || !strings.Contains(a.Summary, "artifact://") {
		t.Fatal("review leaked artifact reference or changed the durable action")
	}
}

func TestApprovalReviewRejectsMissingMismatchedOrUnsafeEvidence(t *testing.T) {
	a, p := reviewFixture(t)

	proposalWrongRepository := p
	proposalWrongRepository.Repository = "other/example"

	proposalWrongExecution := p
	proposalWrongExecution.ExecutionID = "another-attempt"

	proposalChangedCommit := p
	proposalChangedCommit.StagingCommitSHA = strings.Repeat("d", 40)

	proposalInvalidRepository := p
	proposalInvalidRepository.StagingRepository = "operator/fork?query"

	proposalInvalidCommit := p
	proposalInvalidCommit.BaseSHA = "main"

	proposalInvalidated := p
	proposalInvalidated.Status = harness.ProposalInvalidated

	proposalWrongProposalID := p
	proposalWrongProposalID.ID = "other-proposal"

	proposalWrongFindingID := p
	proposalWrongFindingID.FindingID = "other-finding"

	proposalChangedPatchHash := p
	proposalChangedPatchHash.PatchHash = "other-patch"

	proposalChangedValidationHash := p
	proposalChangedValidationHash.ValidationHash = "other-validation"

	proposalEmptyStagingBranch := p
	proposalEmptyStagingBranch.StagingBranch = ""

	proposalInvalidStagedSHA := p
	proposalInvalidStagedSHA.StagingCommitSHA = "branch-name"

	decided := a
	decided.State = harness.ActionApproved
	wrongKind := a
	wrongKind.Kind = "classification-review"
	noProposal := a
	noProposal.ProposalID = ""

	for _, tc := range []struct {
		name        string
		action      harness.ActionItem
		proposal    harness.Proposal
		proposalErr error
	}{
		{name: "missing", action: a, proposal: p, proposalErr: sql.ErrNoRows},
		{name: "wrong repository", action: a, proposal: proposalWrongRepository},
		{name: "wrong execution", action: a, proposal: proposalWrongExecution},
		{name: "changed commit", action: a, proposal: proposalChangedCommit},
		{name: "invalid repository", action: a, proposal: proposalInvalidRepository},
		{name: "invalid commit", action: a, proposal: proposalInvalidCommit},
		{name: "invalidated", action: a, proposal: proposalInvalidated},
		{name: "wrong proposal ID", action: a, proposal: proposalWrongProposalID},
		{name: "wrong finding ID", action: a, proposal: proposalWrongFindingID},
		{name: "changed patch hash", action: a, proposal: proposalChangedPatchHash},
		{name: "changed validation hash", action: a, proposal: proposalChangedValidationHash},
		{name: "empty staging branch", action: a, proposal: proposalEmptyStagingBranch},
		{name: "invalid staged SHA", action: a, proposal: proposalInvalidStagedSHA},
		{name: "decided", action: decided, proposal: p},
		{name: "wrong action kind", action: wrongKind, proposal: p},
		{name: "empty proposal ID", action: noProposal, proposal: p},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reviews, err := New(reviewStore{proposal: tc.proposal, err: tc.proposalErr}).approvalReviews(t.Context(), []harness.ActionItem{tc.action}, nil)
			if err != nil {
				t.Fatalf("load review: %v", err)
			}

			if len(reviews) != 0 {
				t.Errorf("reviews = %+v, want no unsafe review", reviews)
			}
		})
	}
}

func TestApprovalReviewPreservesAbsentFailureSource(t *testing.T) {
	a, p := reviewFixture(t)

	reviews, err := New(reviewStore{proposal: p}).approvalReviews(t.Context(), []harness.ActionItem{a}, nil)
	if err != nil {
		t.Fatalf("load review: %v", err)
	}

	review, ok := reviews[a.ID]
	if !ok {
		t.Fatal("valid bound proposal was omitted")
	}

	if review.FailureURL != "" {
		t.Errorf("failure URL = %q, want unavailable source", review.FailureURL)
	}
}

func TestApprovalReviewPropagatesStorageFailure(t *testing.T) {
	a, p := reviewFixture(t)
	want := errStorageUnavailable

	_, err := New(reviewStore{proposal: p, err: want}).approvalReviews(t.Context(), []harness.ActionItem{a}, nil)
	if !errors.Is(err, want) {
		t.Fatalf("review error=%v, want storage failure", err)
	}
}

func TestCurrentIncludesPersistedApprovalReview(t *testing.T) {
	store := newTestStore(t)

	a, p := reviewFixture(t)
	a.Nonce = "nonce"

	upsertFindingErr := store.UpsertFinding(t.Context(), harness.Finding{
		ID: a.FindingID, Repository: a.Repository, Fingerprint: "failure", ObservationRef: "observation",
		SourceURL: "https://github.com/snapcrafters/example/actions/runs/42",
	})
	if upsertFindingErr != nil {
		t.Fatalf("persist finding: %v", upsertFindingErr)
	}

	saveProposalErr := store.SaveProposal(t.Context(), p)
	if saveProposalErr != nil {
		t.Fatalf("persist proposal: %v", saveProposalErr)
	}

	createActionItemErr := store.CreateActionItem(t.Context(), a)
	if createActionItemErr != nil {
		t.Fatalf("persist action: %v", createActionItemErr)
	}

	call := sourceCall{executionID: a.ExecutionID, repository: a.Repository, findingID: a.FindingID}
	provider := &actionSourceFixture{sources: map[sourceCall]string{call: "https://github.com/snapcrafters/example/actions/runs/42/attempts/2"}}

	view, err := New(store, provider).Current(t.Context())
	if err != nil {
		t.Fatalf("load current dashboard: %v", err)
	}

	review, ok := view.ApprovalReviews[a.ID]
	if !ok {
		t.Fatal("persisted approval review absent")
	}

	if review.StagingCommitSHA != p.StagingCommitSHA {
		t.Errorf("staged SHA = %q, want %q", review.StagingCommitSHA, p.StagingCommitSHA)
	}

	if review.FailureURL != provider.sources[call] {
		t.Errorf("failure URL = %q, want immutable execution source %q", review.FailureURL, provider.sources[call])
	}

	if !slices.Equal(provider.calls, []sourceCall{call}) {
		t.Errorf("source calls = %+v, want [%+v]", provider.calls, call)
	}
}
