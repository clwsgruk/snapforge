package action

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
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
	spy := &publicationSpy{}
	target := ClaimTarget{GitHub: &fakeTarget{}, PullRequestCLI: github.RepositoryCLI{AuthToken: "test", Run: spy.run}}

	event, err := ExecuteClaim(t.Context(), dashboard, request.OperationID, request.Run, target, nil, func() time.Time { return request.OccurredAt })
	if err != nil || event.Outcome != operation.OutcomeStaleBinding || len(spy.calls) != 0 {
		t.Fatalf("stale approval: %s, calls %v, err %v", event.Outcome, spy.calls, err)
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
	review := d.PendingActions[0].Review

	existing := "[[" + pullRequestResponse(review, url) + "]]"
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
	for _, tc := range []struct {
		name string
		want operation.Outcome
	}{
		{"resolved", operation.OutcomeStaleBinding},
		{"expired", operation.OutcomeExpired},
		{"rebound claim", operation.OutcomeStaleBinding},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, req := pullRequestFixture()
			spy := pullRequestCreationSpy(d.PendingActions[0].Review)
			target := ClaimTarget{GitHub: &fakeTarget{}, PullRequestCLI: github.RepositoryCLI{AuthToken: "test", Run: spy.run}}
			fresh, _ := pullRequestFixture()

			switch tc.name {
			case "resolved":
				fresh.Findings[0].Status = observation.FindingResolved
			case "expired":
				fresh.PendingActions[0].ExpiresAt = req.OccurredAt
			case "rebound claim":
				fresh.PendingActions[0].BindingHash = "sha256:" + strings.Repeat("c", 64)
				fresh.Operations[1].Intent.ExpectedBinding = fresh.PendingActions[0].BindingHash
			}

			refresh := func(context.Context) (databranch.Dashboard, error) { return fresh, nil }

			event, err := ExecuteClaim(t.Context(), d, req.OperationID, req.Run, target, refresh, func() time.Time { return req.OccurredAt })
			if err != nil || event.Outcome != tc.want || len(spy.calls) != 4 {
				t.Fatalf("approval recheck: %s, calls %v, err %v", event.Outcome, spy.calls, err)
			}
		})
	}
}

func pullRequestCreationSpy(review *databranch.ProposalReview) *publicationSpy {
	head := []publicationResponse{{output: "main"}, {output: review.BaseSHA}, {output: review.StagingCommitSHA}}
	created := pullRequestResponse(review, "https://github.com/snapcrafters/example/pull/17")

	return &publicationSpy{responses: slices.Concat(head, []publicationResponse{{output: "[[]]"}}, head, []publicationResponse{{output: created}})}
}

func TestPullRequestReentryRejectsDifferentCommitWithoutWriting(t *testing.T) {
	dashboard, req := pullRequestFixture()
	req.Run.Attempt++
	review := dashboard.PendingActions[0].Review
	other := *review
	other.StagingCommitSHA = strings.Repeat("c", 40)
	wrong := pullRequestResponse(&other, "https://github.com/snapcrafters/example/pull/17")
	spy := &publicationSpy{responses: []publicationResponse{{output: "main"}, {output: review.BaseSHA}, {output: "[[" + wrong + "]]"}}}
	target := ClaimTarget{GitHub: &fakeTarget{}, PullRequestCLI: github.RepositoryCLI{AuthToken: "test", Run: spy.run}}

	event, err := ExecuteClaim(t.Context(), dashboard, req.OperationID, req.Run, target, nil, func() time.Time { return req.OccurredAt })
	if !errors.Is(err, errUnobservedEffect) || event.Receipt != nil || len(spy.calls) != 3 || !slices.Contains(spy.calls[2].arguments, "GET") {
		t.Fatalf("reconciliation returned receipt %v, err %v, commands %v", event.Receipt, err, spy.calls)
	}

	for _, call := range spy.calls {
		if slices.Contains(call.arguments, "POST") {
			t.Fatalf("unexpected write on reentry: %v", call.arguments)
		}
	}
}

func pullRequestResponse(review *databranch.ProposalReview, url string) string {
	return fmt.Sprintf(`{"html_url":%q,"head":{"ref":%q,"sha":%q,"repo":{"full_name":%q}},"base":{"ref":"main","sha":%q,"repo":{"full_name":%q}}}`, url, review.StagingBranch, review.StagingCommitSHA, review.StagingRepository, review.BaseSHA, "snapcrafters/example")
}
