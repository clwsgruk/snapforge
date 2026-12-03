package dashboard

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func commentOperation(repo, path string, number int, at time.Time) databranch.Operation {
	return databranch.Operation{
		Kind: operation.KindApply, Status: operation.StatusSucceeded, Outcome: operation.OutcomeCompleted,
		Subject: operation.Subject{Repository: repo}, Intent: &operation.Intent{Action: operation.ActionNotify},
		Receipts: []operation.EffectReceipt{{
			Effect: operation.EffectComment, Repository: repo, Number: number, RecordedAt: at,
			URL: fmt.Sprintf("https://github.com/%s/%s/%d", repo, path, number),
		}},
	}
}

func TestCommentReceiptTimesIdentifyExactDiscussions(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		number := hegel.Draw(ht, hegel.Integers(1, math.MaxInt))
		latest := time.Unix(1700000000, hegel.Draw(ht, hegel.Integers[int64](1, 999999999))).UTC()
		earlier := latest.Add(-time.Nanosecond)
		issue := commentOperation("org/one", "issues", number, earlier)
		pull := commentOperation("org/one", "pull", number, earlier)
		other := commentOperation("org/two", "issues", number, earlier)
		want := map[string]time.Time{
			issue.Receipts[0].URL: latest, pull.Receipts[0].URL: earlier, other.Receipts[0].URL: earlier,
		}

		confirmation := commentOperation("org/one", "issues", number, latest)
		confirmation.Intent = nil
		confirmation.Outcome = operation.OutcomeAlreadyApplied
		confirmation.Receipts[0].URL += "#issuecomment-" + strconv.Itoa(number)
		confirmation.Receipts = append(confirmation.Receipts, pull.Receipts[0])
		ops := []databranch.Operation{issue, confirmation, other}

		if hegel.Draw(ht, hegel.Booleans()) {
			slices.Reverse(ops)
		}

		got := activityReceipts(databranch.Revision{Trusted: true, Dashboard: databranch.Dashboard{Operations: ops}})
		if !maps.Equal(got.comments, want) {
			ht.Fatalf("recorded times = %v, want %v", got.comments, want)
		}
	}, hegel.WithTestCases(1000))
}

func TestUnconfirmedCommentCannotReplaceReceipt(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		number := hegel.Draw(ht, hegel.Integers(1, math.MaxInt))
		path := hegel.Draw(ht, hegel.SampledFrom([]string{"issues", "pull"}))
		at := time.Date(2026, 12, 3, 12, 5, 0, 0, time.UTC)
		valid := commentOperation("org/one", path, number, at)
		invalid := commentOperation("org/one", path, number, at.Add(time.Hour))
		receipt := &invalid.Receipts[0]

		switch hegel.Draw(ht, hegel.Integers(0, 10)) {
		case 0:
			invalid.Status = operation.StatusSkipped
		case 1:
			invalid.Kind = operation.KindDecision
		case 2:
			invalid.Outcome = operation.OutcomePolicyRefused
		case 3:
			invalid.Intent.Action = operation.ActionEnable
		case 4:
			invalid.Receipts = nil
		case 5:
			receipt.Effect = operation.EffectPullRequest
		case 6:
			receipt.URL += hegel.Draw(ht, hegel.SampledFrom([]string{"/", "0", "?", "#", "#top", "#issuecomment-0", "#issuecomment-1x"}))
		case 7:
			receipt.Number = -number
		case 8:
			receipt.Repository = "org/two"
		case 9:
			receipt.RecordedAt = time.Time{}
		case 10:
			invalid.Subject.Repository = "org/two"
		}

		ops := []databranch.Operation{valid, invalid}
		got := activityReceipts(databranch.Revision{Trusted: true, Dashboard: databranch.Dashboard{Operations: ops}})

		want := map[string]time.Time{valid.Receipts[0].URL: at}
		if !maps.Equal(got.comments, want) {
			ht.Fatalf("unconfirmed receipt changed comment times: got %v, want %v", got.comments, want)
		}
	}, hegel.WithTestCases(1000))
}
