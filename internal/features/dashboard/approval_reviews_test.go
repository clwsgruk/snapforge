package dashboard

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/state"
)

var errStorageUnavailable = errors.New("storage unavailable")

type reviewStore struct {
	repository
	proposal harness.Proposal
	finding  harness.Finding
	err      error
}

func (r reviewStore) Proposal(context.Context, string) (harness.Proposal, error) {
	return r.proposal, r.err
}

func (r reviewStore) Finding(context.Context, string) (harness.Finding, error) { return r.finding, nil }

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
	r := reviewStore{proposal: p, finding: harness.Finding{Repository: p.Repository, SourceURL: "https://github.com/snapcrafters/example/actions/runs/42"}}
	source := "https://github.com/snapcrafters/example/actions/runs/42/attempts/2"

	reviews, err := New(r).approvalReviews(t.Context(), []harness.ActionItem{a}, map[string]string{a.ID: source})
	if err != nil {
		t.Fatalf("load approval reviews: %v", err)
	}

	review, ok := reviews[a.ID]
	if !ok || review.Summary != "Fix the release timeout." || review.FailureURL != source {
		t.Fatalf("review = %+v, present=%v", review, ok)
	}

	if review.CompareURL != "https://github.com/snapcrafters/example/compare/"+p.BaseSHA+"..."+p.StagingCommitSHA || review.BranchURL != "https://github.com/operator/renamed-fork/tree/maintenance%2Ffinding-1" {
		t.Fatalf("incorrect comparison or branch: %+v", review)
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
	for _, name := range []string{"missing", "wrong repository", "wrong execution", "changed commit", "invalid repository", "invalid commit", "invalidated", "decided"} {
		t.Run(name, func(t *testing.T) {
			a, p := reviewFixture(t)
			r := reviewStore{proposal: p}

			switch name {
			case "missing":
				r.err = sql.ErrNoRows
			case "wrong repository":
				r.proposal.Repository = "other/example"
			case "wrong execution":
				r.proposal.ExecutionID = "another-attempt"
			case "changed commit":
				r.proposal.StagingCommitSHA = strings.Repeat("d", 40)
			case "invalid repository":
				r.proposal.StagingRepository = "operator/fork?query"
			case "invalid commit":
				r.proposal.BaseSHA = "main"
			case "invalidated":
				r.proposal.Status = harness.ProposalInvalidated
			case "decided":
				a.State = harness.ActionApproved
			}

			reviews, err := New(r).approvalReviews(t.Context(), []harness.ActionItem{a}, nil)
			if err != nil || len(reviews) != 0 {
				t.Fatalf("reviews=%+v, error=%v", reviews, err)
			}
		})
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
	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatalf("open review store: %v", err)
	}

	t.Cleanup(func() {
		closeErr := store.Close()
		if closeErr != nil {
			t.Errorf("close review store: %v", closeErr)
		}
	})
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

	provider := actionSourceFixture{source: "https://github.com/snapcrafters/example/actions/runs/42/attempts/2"}

	view, err := New(store, provider).Current(t.Context())
	if err != nil {
		t.Fatalf("load current dashboard: %v", err)
	}

	review, ok := view.ApprovalReviews[a.ID]
	if !ok || review.StagingCommitSHA != p.StagingCommitSHA || review.FailureURL == "" {
		t.Fatalf("current review=%+v, present=%v", review, ok)
	}
}
