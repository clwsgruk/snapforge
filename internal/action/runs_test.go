package action

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

const applyBinding = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

type targetCall struct {
	method, path string
}

type fakeTarget struct {
	calls      []targetCall
	runAttempt int
	headSHA    string
	status     string
	conclusion string
}

func (f *fakeTarget) Get(_ context.Context, path string, target any) error {
	f.calls = append(f.calls, targetCall{method: "GET", path: path})

	attempt := f.runAttempt
	if attempt == 0 {
		attempt = 1
	}

	encoded := []byte(fmt.Sprintf(`{"run_attempt":%d,"head_sha":%q,"status":%q,"conclusion":%q}`, attempt, f.headSHA, f.status, f.conclusion))

	return json.Unmarshal(encoded, target)
}

func (f *fakeTarget) Do(_ context.Context, method, path string, _ any) error {
	f.calls = append(f.calls, targetCall{method: method, path: path})

	return nil
}

func applyFixture(action operation.Action) (databranch.Dashboard, Request) {
	now := time.Date(2026, time.November, 30, 12, 5, 0, 0, time.UTC)
	subject := operation.Subject{Repository: "snapcrafters/example", FindingID: "finding-one", ActionID: "action-one"}
	lineage := operation.Lineage{ParentOperationID: "op-repair-one"}
	pending := databranch.PendingAction{
		ID: "action-one", Repository: subject.Repository, FindingID: subject.FindingID, OperationID: lineage.ParentOperationID,
		State: databranch.ActionApproved, RequestID: "req-one", BindingHash: applyBinding, CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour),
		Effect: &databranch.EffectBinding{
			Run: &operation.EffectTargetRun{Repository: subject.Repository, ID: 99, Attempt: 1}, HeadSHA: strings.Repeat("a", 40),
		},
	}
	intent := operation.NewIntent(action, pending.ID, applyBinding, "")
	decision := databranch.Operation{
		ID: "op-decision-req-one", Kind: operation.KindDecision, Status: operation.StatusSucceeded,
		Outcome: operation.OutcomeApproved, Subject: subject, Lineage: lineage, RequestID: "req-one", Intent: &intent,
	}
	request := Request{
		OperationID: "op-apply-req-one", RequestID: "req-one", Action: action, SubjectID: pending.ID,
		ExpectedBinding: applyBinding, Actor: operation.OperatorActor, Subject: subject, Lineage: lineage,
		Run: operation.Run{Repository: "clwsgruk/snapforge", Workflow: OperatorWorkflow, ID: 43, Attempt: 1}, OccurredAt: now,
	}

	reservation := databranch.Operation{
		ID: request.OperationID, Kind: operation.KindApply, Status: operation.StatusPending, Intent: &intent,
		RequestID: request.RequestID, Subject: request.Subject, Lineage: request.Lineage, CreatedAt: now,
		Owner: &operation.ClaimOwner{Run: request.Run, Ref: operation.ControllerRef},
	}

	dashboard := databranch.Dashboard{
		PendingActions: []databranch.PendingAction{pending}, Operations: []databranch.Operation{decision, reservation},
		AllowedControls: []databranch.Control{{Action: string(action), SubjectID: pending.ID, BindingHash: applyBinding, Enabled: true}},
	}
	if action == operation.ActionRerun {
		observeRerun(&dashboard, request, 99, 1, "failure")
	}

	return dashboard, request
}

func executeFixture(t *testing.T, d databranch.Dashboard, req Request, target GitHub) (operation.Envelope, error) {
	t.Helper()

	refresh := func(context.Context) (databranch.Dashboard, error) { return d, nil }

	return ExecuteClaim(t.Context(), d, req.OperationID, req.Run, ClaimTarget{GitHub: target}, refresh, func() time.Time { return req.OccurredAt })
}

func TestExecuteWithoutCredentialRecordsSkipAfterBindingChecks(t *testing.T) {
	dashboard, request := applyFixture(operation.ActionRerun)

	envelope, err := executeFixture(t, dashboard, request, nil)
	if err != nil {
		t.Fatalf("ExecuteClaim(): %v", err)
	}

	if envelope.Outcome != operation.OutcomeSkippedNoWriteCredential || envelope.Reason != "skipped: no write credential" || !envelope.OperatorRetryAllowed {
		t.Fatalf("skip envelope = %+v", envelope)
	}
}

func TestExecuteRejectsStaleApprovalWithZeroTargetCalls(t *testing.T) {
	dashboard, request := applyFixture(operation.ActionRerun)
	dashboard.PendingActions[0].BindingHash = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	target := &fakeTarget{runAttempt: 1, headSHA: strings.Repeat("a", 40), status: "completed", conclusion: "failure"}

	envelope, err := executeFixture(t, dashboard, request, target)
	if err != nil {
		t.Fatalf("ExecuteClaim(): %v", err)
	}

	if envelope.Outcome != operation.OutcomeStaleBinding || len(target.calls) != 0 {
		t.Fatalf("stale outcome = %s, target calls = %+v", envelope.Outcome, target.calls)
	}
}

func TestExecuteRerunsOnlyTheBoundFailedAttempt(t *testing.T) {
	for _, attempt := range []int{1, 2, 37} {
		dashboard, request := applyFixture(operation.ActionRerun)
		observeRerun(&dashboard, request, 99, attempt, "failure")
		target := &fakeTarget{runAttempt: attempt, headSHA: strings.Repeat("a", 40), status: "completed", conclusion: "failure"}

		envelope, err := executeFixture(t, dashboard, request, target)
		if err != nil || envelope.Outcome != operation.OutcomeCompleted || envelope.Receipt == nil || envelope.Receipt.Validate() != nil ||
			envelope.Receipt.TargetRun.Attempt != attempt || len(target.calls) != 2 || target.calls[1] != (targetCall{"POST", "repos/snapcrafters/example/actions/runs/99/rerun-failed-jobs"}) {
			t.Fatalf("bound attempt %d: outcome %s, calls %+v, err %v", attempt, envelope.Outcome, target.calls, err)
		}
	}

	dashboard, request := applyFixture(operation.ActionRerun)
	observeRerun(&dashboard, request, 99, 2, "failure")

	target := &fakeTarget{runAttempt: 1, headSHA: strings.Repeat("a", 40), status: "completed", conclusion: "failure"}

	envelope, err := executeFixture(t, dashboard, request, target)
	if err != nil || envelope.Outcome != operation.OutcomePolicyRefused || hasWriteCall(target.calls) {
		t.Fatalf("earlier live attempt: outcome %s, calls %+v, err %v", envelope.Outcome, target.calls, err)
	}
}

func TestRerunRecognizesLaterAttemptOnlyAtBoundHead(t *testing.T) {
	for _, tc := range []struct {
		name string
		head string
		want operation.Outcome
	}{
		{name: "same head", head: strings.Repeat("a", 40), want: operation.OutcomeAlreadyApplied},
		{name: "changed head", head: strings.Repeat("b", 40), want: operation.OutcomePolicyRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dashboard, request := applyFixture(operation.ActionRerun)
			target := &fakeTarget{runAttempt: 2, headSHA: tc.head, status: "in_progress"}

			envelope, err := executeFixture(t, dashboard, request, target)
			if err != nil || envelope.Outcome != tc.want || len(target.calls) != 1 || target.calls[0].method != "GET" {
				t.Fatalf("rerun outcome = %s, want %s, calls = %+v, error = %v", envelope.Outcome, tc.want, target.calls, err)
			}
		})
	}
}

func TestExecuteCancelRechecksHeadBeforeWriting(t *testing.T) {
	dashboard, request := applyFixture(operation.ActionCancel)
	target := &fakeTarget{runAttempt: 1, headSHA: strings.Repeat("b", 40), status: "in_progress"}

	envelope, err := executeFixture(t, dashboard, request, target)
	if err != nil {
		t.Fatalf("ExecuteClaim(): %v", err)
	}

	if envelope.Outcome != operation.OutcomePolicyRefused || len(target.calls) != 1 || target.calls[0].method != "GET" {
		t.Fatalf("changed-head outcome = %s, calls = %+v", envelope.Outcome, target.calls)
	}
}

func TestExecuteInvalidatedReservationHasZeroTargetCalls(t *testing.T) {
	dashboard, request := applyFixture(operation.ActionRerun)
	dashboard.PendingActions[0].State = databranch.ActionInvalidated
	target := &fakeTarget{runAttempt: 1, headSHA: strings.Repeat("a", 40), status: "completed", conclusion: "failure"}

	envelope, err := executeFixture(t, dashboard, request, target)
	if err != nil {
		t.Fatalf("ExecuteClaim(): %v", err)
	}

	if envelope.Outcome != operation.OutcomeStaleBinding || len(target.calls) != 0 {
		t.Fatalf("invalidated-reservation outcome = %s, calls = %+v", envelope.Outcome, target.calls)
	}
}

func TestExecuteReplayReturnsOriginalOutcomeWithoutTargetCalls(t *testing.T) {
	dashboard, request := applyFixture(operation.ActionRerun)
	intent := request.intent()
	dashboard.Operations[1] = databranch.Operation{
		ID: request.OperationID, Kind: operation.KindApply, Status: operation.StatusSucceeded,
		Outcome: operation.OutcomeCompleted, Reason: "original rerun receipt", Subject: request.Subject,
		Lineage: request.Lineage, RequestID: request.RequestID, Intent: &intent, Owner: dashboard.Operations[1].Owner,
	}
	target := &fakeTarget{}

	envelope, err := executeFixture(t, dashboard, request, target)
	if err != nil {
		t.Fatalf("ExecuteClaim(): %v", err)
	}

	if envelope.Reason != "original rerun receipt" || len(target.calls) != 0 {
		t.Fatalf("replay envelope = %+v, target calls = %+v", envelope, target.calls)
	}
}

func TestReenteringApplyOnlyConfirmsObservedRunEffects(t *testing.T) {
	dashboard, request := applyFixture(operation.ActionRerun)
	dashboard.Operations[1].Status, dashboard.Operations[1].Outcome = operation.StatusUnknown, operation.OutcomeUnknown
	request.Run.Attempt++
	observeRerun(&dashboard, request, 99, 2, "failure")

	target := &fakeTarget{runAttempt: 2, headSHA: strings.Repeat("a", 40), status: "completed", conclusion: "failure"}

	_, err := executeFixture(t, dashboard, request, target)
	if !errors.Is(err, errUnobservedEffect) || hasWriteCall(target.calls) {
		t.Fatalf("uncertain effect response = %v, calls = %+v", err, target.calls)
	}

	target.runAttempt = 3

	envelope, err := executeFixture(t, dashboard, request, target)
	if err != nil || envelope.Outcome != operation.OutcomeAlreadyApplied || envelope.Receipt == nil ||
		envelope.Receipt.TargetRun.Attempt != 2 || hasWriteCall(target.calls) {
		t.Fatalf("confirmed effect = %+v, calls = %+v, error = %v", envelope, target.calls, err)
	}

	dashboard.Operations[1].Intent.GuidanceDigest = "unexpected"
	target.calls = nil

	_, err = executeFixture(t, dashboard, request, target)
	if !errors.Is(err, errInvalidRequest) || len(target.calls) != 0 {
		t.Fatalf("changed intent = %v, calls = %+v", err, target.calls)
	}
}

func TestCancellationRefusesNaturallyCompletedRun(t *testing.T) {
	dashboard, request := applyFixture(operation.ActionCancel)
	target := &fakeTarget{runAttempt: 1, headSHA: strings.Repeat("a", 40), status: "completed", conclusion: "success"}

	envelope, err := executeFixture(t, dashboard, request, target)
	if err != nil || envelope.Outcome != operation.OutcomePolicyRefused || envelope.Receipt != nil || hasWriteCall(target.calls) {
		t.Fatalf("completed-run cancellation = %+v, calls = %+v, error = %v", envelope, target.calls, err)
	}
}

func observeRerun(d *databranch.Dashboard, request Request, id int64, attempt int, conclusion string) {
	action := &d.PendingActions[0]
	action.Kind = string(operation.ActionRerun)
	action.Effect.Run.ID, action.Effect.Run.Attempt = id, attempt

	action.Effect.TimeoutConclusion = ""
	if conclusion == "cancelled" || conclusion == "timed_out" {
		action.Effect.TimeoutConclusion = conclusion
	}

	observed := observation.WorkflowRun{
		Repository: action.Repository, ID: id, Attempt: attempt, HeadSHA: action.Effect.HeadSHA, Status: "completed", Conclusion: conclusion,
	}
	d.Observations.FailedRuns = []observation.WorkflowRun{observed}
	d.LastScan = &databranch.Scan{ID: "scan", Status: databranch.ScanComplete}
	d.Coverage = []databranch.RepositoryCoverage{{Repository: action.Repository, ScanID: d.LastScan.ID, CollectedAt: request.OccurredAt}}
	d.Findings = []observation.Finding{{
		ID: action.FindingID, Repository: action.Repository, SourceURL: observed.AttemptURL(),
		Status: observation.FindingOpen, Kind: "failed-run", LastSeenAt: request.OccurredAt,
	}}
	d.Classifications = []observation.Classification{{
		ID: "timeout", FindingID: action.FindingID, Repository: action.Repository,
		SourceURL: observed.AttemptURL(), CreatedAt: request.OccurredAt, Disposition: observation.Transient, Authoritative: true, GitHubJobTimeout: action.Effect.TimeoutConclusion != "",
	}}
}

func timeoutClaim(workflow, conclusion string, id int64, attempt int) (databranch.Dashboard, databranch.Operation) {
	d, request := applyFixture(operation.ActionRerun)
	observeRerun(&d, request, id, attempt, conclusion)

	claim := &d.Operations[1]
	request.Run.Workflow = workflow

	claim.Owner = &operation.ClaimOwner{Run: request.Run, Ref: "refs/heads/main"}
	if workflow == operation.MonitorWorkflow {
		claim.ID, claim.RequestID = claim.Subject.AutomaticEffectIDs(operation.ActionRerun, "")
		d.PendingActions[0].RequestID, d.PendingActions[0].State = claim.RequestID, databranch.ActionSubmitted
	}

	return d, *claim
}

func TestTimeoutRerunChecksTheBoundAttemptBeforeWriting(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		id := hegel.Draw(ht, hegel.Integers[int64](1, math.MaxInt64))
		attempt := hegel.Draw(ht, hegel.Integers(1, math.MaxInt-1))

		workflow := hegel.Draw(ht, hegel.SampledFrom([]string{OperatorWorkflow, operation.MonitorWorkflow}))
		for _, conclusion := range []string{"cancelled", "timed_out"} {
			d, claim := timeoutClaim(workflow, conclusion, id, attempt)
			checkTimeoutRerun(t, ht, d, claim)
		}
	})
}

func checkTimeoutRerun(t *testing.T, ht *hegel.T, d databranch.Dashboard, claim databranch.Operation) {
	ht.Helper()

	now := func() time.Time { return claim.CreatedAt }
	binding := d.PendingActions[0].Effect

	run := binding.Run
	for _, tc := range []struct {
		name, head, status, conclusion string
		attempt                        int
		stale                          bool
		want                           operation.Outcome
	}{
		{"current", binding.HeadSHA, "completed", binding.TimeoutConclusion, run.Attempt, false, operation.OutcomeCompleted},
		{"changed conclusion", binding.HeadSHA, "completed", "failure", run.Attempt, false, operation.OutcomePolicyRefused},
		{"still running", binding.HeadSHA, "in_progress", binding.TimeoutConclusion, run.Attempt, false, operation.OutcomePolicyRefused},
		{"new head", strings.Repeat("b", 40), "completed", binding.TimeoutConclusion, run.Attempt, false, operation.OutcomePolicyRefused},
		{"next attempt", binding.HeadSHA, "queued", "", run.Attempt + 1, false, operation.OutcomeAlreadyApplied},
		{"diagnosis withdrawn before POST", binding.HeadSHA, "completed", binding.TimeoutConclusion, run.Attempt, true, operation.OutcomeStaleBinding},
	} {
		target := &fakeTarget{runAttempt: tc.attempt, headSHA: tc.head, status: tc.status, conclusion: tc.conclusion}
		refresh := func(context.Context) (databranch.Dashboard, error) {
			fresh := d
			fresh.Classifications = slices.Clone(d.Classifications)
			fresh.Classifications[0].GitHubJobTimeout = !tc.stale

			return fresh, nil
		}

		event, err := ExecuteClaim(t.Context(), d, claim.ID, claim.Owner.Run, ClaimTarget{GitHub: target}, refresh, now)
		if err != nil || event.Outcome != tc.want {
			ht.Fatalf("%s %s %s: outcome %s, error %v", claim.Owner.Run.Workflow, binding.TimeoutConclusion, tc.name, event.Outcome, err)
		}

		if tc.want != operation.OutcomeCompleted && hasWriteCall(target.calls) {
			ht.Fatalf("%s performed a write: %+v", tc.name, target.calls)
		}

		switch tc.want {
		case operation.OutcomeCompleted:
			post := targetCall{"POST", fmt.Sprintf("repos/%s/actions/runs/%d/rerun-failed-jobs", run.Repository, run.ID)}

			get := targetCall{"GET", fmt.Sprintf("repos/%s/actions/runs/%d", run.Repository, run.ID)}
			if !slices.Equal(target.calls, []targetCall{get, post}) {
				ht.Fatalf("request for %+v: calls %+v", run, target.calls)
			}

			fallthrough
		case operation.OutcomeAlreadyApplied:
			if event.Receipt == nil || event.Receipt.TargetRun == nil || *event.Receipt.TargetRun != *run {
				ht.Fatalf("missing receipt for %+v: %+v", run, event.Receipt)
			}
		}
	}
}

func TestRerunRejectsStaleObservationsBeforeAccessingTarget(t *testing.T) {
	d, request := applyFixture(operation.ActionRerun)
	for _, conclusion := range []string{"failure", "cancelled", "timed_out"} {
		observeRerun(&d, request, 99, 1, conclusion)
		d.Coverage[0].Stale = true
		target := &fakeTarget{}

		event, err := executeFixture(t, d, request, target)
		if err != nil || event.Outcome != operation.OutcomeStaleBinding || len(target.calls) != 0 {
			t.Fatalf("stale %s: outcome %s, calls %+v, err %v", conclusion, event.Outcome, target.calls, err)
		}
	}
}

func TestOlderPagesClaimsNeedFreshReviewBeforeAccessingTarget(t *testing.T) {
	for _, workflow := range []string{OperatorWorkflow, operation.MonitorWorkflow} {
		for _, classifier := range []string{"github-pages-state", "job-consensus"} {
			d, claim := timeoutClaim(workflow, "failure", 99, 1)
			finding := &d.Findings[0]
			finding.ObservationRef = "scan:old"
			verdict := &d.Classifications[0]
			verdict.ClassifierID = classifier
			verdict.ID = operation.AssessmentID(finding.ID, finding.ObservationRef, "triage-v22", classifier)
			target := &fakeTarget{}

			event, err := ExecuteClaim(t.Context(), d, claim.ID, claim.Owner.Run, ClaimTarget{GitHub: target}, nil, func() time.Time { return claim.CreatedAt })
			if err != nil || event.Outcome != operation.OutcomeStaleBinding || len(target.calls) > 0 {
				t.Fatalf("%s %s outcome %s, calls %+v, err %v", workflow, classifier, event.Outcome, target.calls, err)
			}
		}
	}
}

func TestRerunNeverMatchesTwoEmptyAttemptLinks(t *testing.T) {
	d, _ := timeoutClaim(OperatorWorkflow, "failure", 99, 1)
	repo := "snapcrafters/.github"
	d.Findings[0].Repository = repo
	d.Findings[0].SourceURL = ""
	d.Observations.FailedRuns[0].Repository = repo
	d.Classifications[0].Repository = repo

	d.Classifications[0].SourceURL = ""
	if binding := databranch.CurrentRerunBinding(d, d.Findings[0]); binding != nil {
		t.Fatalf("missing link produced rerun binding %+v", binding)
	}

	receipt := runReceipt(operation.EffectRerun, operation.EffectTargetRun{Repository: repo, ID: 99, Attempt: 1})

	receipt.RecordedAt = d.Findings[0].LastSeenAt
	if err := receipt.Validate(); err != nil || receipt.URL != "https://github.com/snapcrafters/.github/actions/runs/99/attempts/1" {
		t.Fatalf("legacy receipt: %q, error = %v", receipt.URL, err)
	}
}
