package action

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

var errLostPRResponse = errors.New("simulated lost response after pull request creation")

type lostResponseSubmitter struct {
	inputs    []SubmitInput
	url       string
	creations int
}

func (s *lostResponseSubmitter) Submit(_ context.Context, input SubmitInput) (string, error) {
	s.inputs = append(s.inputs, input)
	if s.url == "" {
		s.url = "https://github.com/snapcrafters/example/pull/17"
		s.creations++

		return "", errLostPRResponse
	}

	// The retry's remote lookup finds the PR created before the lost response.
	return s.url, nil
}

func pullRequestFixture() (databranch.Dashboard, Request) {
	dashboard, request := applyFixture(operation.ActionApprove)
	dashboard.PendingActions[0].ProposalID = "proposal-one"
	dashboard.PendingActions[0].Summary = "fix(build): repair the packaged application"
	dashboard.PendingActions[0].Review = &databranch.ProposalReview{
		BaseSHA: strings.Repeat("a", 40), StagingRepository: "clwsgruk/example",
		StagingBranch: "snapforge/proposal-one", StagingCommitSHA: strings.Repeat("b", 40),
	}
	request.Subject.ProposalID = "proposal-one"

	dashboard.Findings = []observation.Finding{{
		ID: request.Subject.FindingID, Repository: request.Subject.Repository, Status: observation.FindingOpen,
	}}
	dashboard.Classifications = []observation.Classification{{
		ID: "current-defect", FindingID: request.Subject.FindingID, Repository: request.Subject.Repository,
		Disposition: observation.NonTransient, Authoritative: true, Summary: "A source defect",
	}}

	for index := range dashboard.Operations {
		dashboard.Operations[index].Subject.ProposalID = "proposal-one"
	}

	return dashboard, request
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

func TestPullRequestReceiptAgreesWithReconciliation(t *testing.T) {
	const base = "https://github.com/snapcrafters/example/pull/"

	hegel.Test(t, func(ht *hegel.T) {
		number := hegel.Draw(ht, hegel.Integers(1, math.MaxInt))
		id := strconv.Itoa(number)
		checkPullRequestReceipt(t, ht, base+id, number)
		invalid := hegel.Draw(ht, hegel.SampledFrom([]string{
			base, base + "0", base + "0" + id, base + "+" + id, base + "-" + id, base + "%31" + id,
			base + id + "/", base + id + "?q=1", base + id + "#x", base + strconv.Itoa(math.MaxInt) + "0",
			"https://github.com/other/example/pull/" + id, "https://github.com/snapcrafters/other/pull/" + id,
		}))
		checkPullRequestReceipt(t, ht, invalid, 0)
	}, hegel.WithTestCases(1000))
}

func checkPullRequestReceipt(t *testing.T, ht *hegel.T, url string, number int) {
	ht.Helper()

	d, req := pullRequestFixture()
	req.Run.Workflow = OperatorWorkflow
	d.Operations[1].Owner = &operation.ClaimOwner{Run: req.Run, Ref: operation.ControllerRef}
	review := d.PendingActions[0].Review

	existing := fmt.Sprintf(`[[{"html_url":%q,"head":{"ref":%q,"sha":%q,"repo":{"full_name":%q}},"base":{"ref":"main","sha":%q,"repo":{"full_name":%q}}}]]`, url, review.StagingBranch, review.StagingCommitSHA, review.StagingRepository, review.BaseSHA, req.Subject.Repository)
	for index, outcome := range []operation.Outcome{operation.OutcomeCompleted, operation.OutcomeAlreadyApplied} {
		responses := []publicationResponse{{output: "main"}, {output: review.BaseSHA}}
		if index == 0 {
			responses = append(responses, publicationResponse{output: review.StagingCommitSHA})
		}

		spy := &publicationSpy{responses: append(responses, publicationResponse{output: existing})}
		target := ClaimTarget{GitHub: &fakeTarget{}, PullRequestCLI: github.RepositoryCLI{AuthToken: "test", Run: spy.run}}
		run := req.Run
		run.Attempt += index

		event, err := ExecuteClaim(t.Context(), d, req.OperationID, run, target, nil, func() time.Time { return req.OccurredAt })
		if number == 0 {
			if !errors.Is(err, errInvalidPRURL) || event.Receipt != nil {
				ht.Fatalf("attempt %d accepted malformed URL %q: %+v %v", run.Attempt, url, event, err)
			}

			continue
		}

		if err != nil || event.Outcome != outcome || event.Receipt == nil || event.Receipt.Number != number || event.Receipt.URL != url || event.Validate() != nil || len(spy.calls) != len(spy.responses) {
			ht.Fatalf("attempt %d URL %q: event %+v, err %v, validation %v", run.Attempt, url, event, err, event.Validate())
		}
	}
}

func TestApprovalBeforeWriteRejectsChangedFindingOrExpiry(t *testing.T) {
	t.Parallel()

	dashboard, request := pullRequestFixture()
	if err := RecheckApprovalForWrite(dashboard, request, request.OccurredAt); err != nil {
		t.Fatalf("valid stored approval with an older review shape was refused: %v", err)
	}

	expired := dashboard.PendingActions[0].ExpiresAt
	if err := RecheckApprovalForWrite(dashboard, request, expired.Add(time.Second)); !errors.Is(err, ErrApprovalExpired) {
		t.Fatalf("expired approval recheck: %v", err)
	}

	dashboard.Findings[0].Status = observation.FindingResolved
	submitter := &lostResponseSubmitter{}

	result, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: &fakeTarget{}, PullRequests: submitter})
	if err != nil || result.Outcome != operation.OutcomeStaleBinding || len(submitter.inputs) != 0 {
		t.Fatalf("resolved finding reached PR submission: result=%s, err=%v, submissions=%v", result.Outcome, err, submitter.inputs)
	}
}
