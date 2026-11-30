package apply

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"hegel.dev/go/hegel"
)

var errLostPRResponse = errors.New("simulated lost response after pull request creation")

type lostResponseSubmitter struct {
	inputs    []remediation.SubmitInput
	url       string
	creations int
}

func (s *lostResponseSubmitter) Submit(_ context.Context, input remediation.SubmitInput) (string, error) {
	s.inputs = append(s.inputs, input)
	if s.url == "" {
		s.url = "https://github.com/snapcrafters/example/pull/17"
		s.creations++

		return "", errLostPRResponse
	}

	// The retry's remote lookup finds the PR created before the lost response.
	return s.url, nil
}

func pullRequestFixture() (snapshot.Dashboard, Request) {
	dashboard, request := applyFixture(operation.ActionApprove)
	dashboard.PendingActions[0].ProposalID = "proposal-one"
	dashboard.PendingActions[0].Summary = "fix(build): repair the packaged application"
	dashboard.PendingActions[0].Review = &snapshot.ProposalReview{
		BaseSHA: strings.Repeat("a", 40), StagingRepository: "clwsgruk/example",
		StagingBranch: "snapforge/proposal-one", StagingCommitSHA: strings.Repeat("b", 40),
	}
	request.Subject.ProposalID = "proposal-one"

	for index := range dashboard.Operations {
		dashboard.Operations[index].Subject.ProposalID = "proposal-one"
	}

	return dashboard, request
}

func TestExecutePullRequestReusesCreationAfterLostResponse(t *testing.T) {
	dashboard, request := pullRequestFixture()
	submitter := &lostResponseSubmitter{}

	_, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: &fakeTarget{}, PullRequests: submitter})
	if !errors.Is(err, errLostPRResponse) {
		t.Fatalf("first Execute() error = %v, want lost response", err)
	}

	envelope, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: &fakeTarget{}, PullRequests: submitter})
	if err != nil {
		t.Fatalf("retry Execute(): %v", err)
	}

	if envelope.Outcome != operation.OutcomeCompleted || !strings.Contains(envelope.Reason, submitter.url) ||
		envelope.Receipt == nil || envelope.Receipt.Number != 17 || envelope.Validate() != nil ||
		submitter.creations != 1 || len(submitter.inputs) != 2 {
		t.Fatalf("retry outcome = %+v, creations = %d, submissions = %d", envelope, submitter.creations, len(submitter.inputs))
	}

	if submitter.inputs[0] != submitter.inputs[1] {
		t.Fatalf("retry changed its immutable PR input: first = %+v, second = %+v", submitter.inputs[0], submitter.inputs[1])
	}
}

func TestExecuteStalePullRequestHasZeroSubmissions(t *testing.T) {
	dashboard, request := pullRequestFixture()
	dashboard.PendingActions[0].Review.BaseSHA = strings.Repeat("c", 40)
	dashboard.PendingActions[0].BindingHash = "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	submitter := &lostResponseSubmitter{}

	envelope, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: &fakeTarget{}, PullRequests: submitter})
	if err != nil {
		t.Fatalf("Execute(): %v", err)
	}

	if envelope.Outcome != operation.OutcomeStaleBinding || len(submitter.inputs) != 0 {
		t.Fatalf("changed review outcome = %s, submissions = %d", envelope.Outcome, len(submitter.inputs))
	}
}

func TestPullRequestURLRejectsNonNumericSuffix(t *testing.T) {
	const base = "https://github.com/snapcrafters/example/pull/17"

	hegel.Test(t, func(ht *hegel.T) {
		suffix := hegel.Draw(ht, hegel.Text().MaxSize(32))

		got := validPullRequestURL("snapcrafters/example", base+suffix)
		want := prNumberPath.MatchString("/snapcrafters/example/pull/17" + suffix)

		if got != want {
			ht.Fatalf("URL suffix %q accepted = %t, want %t", suffix, got, want)
		}
	})
}

type recoverableSubmitter struct {
	submissions int
	lookups     []remediation.SubmitInput
}

func (s *recoverableSubmitter) Submit(context.Context, remediation.SubmitInput) (string, error) {
	s.submissions++

	return "", errLostPRResponse
}

func (s *recoverableSubmitter) FindApprovedPullRequest(_ context.Context, input remediation.SubmitInput) (string, error) {
	s.lookups = append(s.lookups, input)

	return "https://github.com/snapcrafters/example/pull/17", nil
}

func TestPullRequestReentryUsesReadOnlyExactCommitLookup(t *testing.T) {
	dashboard, request := pullRequestFixture()
	submitter := &recoverableSubmitter{}
	request.Run.Attempt++

	envelope, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: &fakeTarget{}, PullRequests: submitter})
	if err != nil || envelope.Outcome != operation.OutcomeAlreadyApplied || envelope.Receipt == nil ||
		envelope.Receipt.Number != 17 || submitter.submissions != 0 || len(submitter.lookups) != 1 ||
		submitter.lookups[0].StagingCommitSHA != dashboard.PendingActions[0].Review.StagingCommitSHA {
		t.Fatalf("reconciled PR = %+v, lookups = %+v, submissions = %d, error = %v", envelope, submitter.lookups, submitter.submissions, err)
	}
}
