// Package operation defines the operation and result envelope contract shared
// by Snapforge workers, the data-branch ledger and the dashboard databranch.
//
// Every worker job (scan, repair, decision, apply, sweep and measure) reports one
// immutable Envelope. The publisher accepts only envelopes that decode and
// validate; anything else becomes a worker-error failure record through
// Normalize, so a malformed result can never claim success.
package operation

import "slices"

// Kind is the type of work an operation performs.
type Kind string

const (
	// KindScan collects observations for the inventory in one monitor run.
	KindScan Kind = "scan"
	// KindClassify evaluates a scan finding with an isolated read-only agent.
	KindClassify Kind = "classify"
	// KindRepair runs the bounded agent repair and validation loop for a finding.
	KindRepair Kind = "repair"
	// KindDecision binds an operator decision to a proposal or action.
	KindDecision Kind = "decision"
	// KindApply performs one guarded target-repository effect.
	KindApply Kind = "apply"
	// KindMeasure records the weekly data-branch size and fetch measurements.
	KindMeasure Kind = "measure"
)

// Status is the lifecycle state of an operation.
type Status string

const (
	// StatusPending is recorded before the operation's workflow is dispatched.
	StatusPending Status = "pending"
	// StatusRunning is recorded when a workflow run admits the operation.
	StatusRunning Status = "running"
	// StatusSucceeded is a terminal state in which the operation achieved its goal.
	StatusSucceeded Status = "succeeded"
	// StatusFailed is a terminal state with a typed failure outcome.
	StatusFailed Status = "failed"
	// StatusSkipped is a terminal state in which policy or credentials prevented the effect.
	StatusSkipped Status = "skipped"
	// StatusCancelled is a terminal state for a cancelled workflow run.
	StatusCancelled Status = "cancelled"
	// StatusUnknown is a terminal state recorded when no outcome is recoverable.
	StatusUnknown Status = "unknown"
)

// Terminal reports whether s ends the operation.
func (s Status) Terminal() bool {
	switch s {
	case StatusSucceeded, StatusFailed, StatusSkipped, StatusCancelled, StatusUnknown:
		return true
	default:
		return false
	}
}

func (s Status) valid() bool {
	return s == StatusPending || s == StatusRunning || s.Terminal()
}

// Outcome is the typed reason a terminal operation ended. A workflow run that
// records any outcome has accounted for its work and may finish successfully,
// even when the operation itself failed.
type Outcome string

const (
	// OutcomeCompleted is a successful scan, sweep or apply.
	OutcomeCompleted Outcome = "completed"
	// OutcomeAlreadyApplied found the target effect already present, such as an existing PR or comment.
	OutcomeAlreadyApplied Outcome = "already-applied"
	// OutcomeScanIncomplete means some batches or repositories returned no result.
	OutcomeScanIncomplete Outcome = "scan-incomplete"
	// OutcomeInventoryUnavailable means the Tokenator inventory could not be fetched or parsed.
	OutcomeInventoryUnavailable Outcome = "inventory-unavailable"
	// OutcomeValidated is a repair candidate that passed every parity validator.
	OutcomeValidated Outcome = "validated"
	// OutcomeStaged identifies a validated candidate pushed to its bound fork.
	OutcomeStaged Outcome = "staged"
	// OutcomeRepairEvidenceWithheld stops staging when the exact candidate cannot be published safely.
	OutcomeRepairEvidenceWithheld Outcome = "repair-evidence-withheld"
	// OutcomeNoChange means the agent explicitly reported no change on an unchanged tree.
	OutcomeNoChange Outcome = "no-change"
	// OutcomeNoPatch means a repair failed to produce the expected patch.
	OutcomeNoPatch Outcome = "no-patch"
	// OutcomeValidationExhausted means the final allowed candidate was rejected.
	OutcomeValidationExhausted Outcome = "validation-exhausted"
	// OutcomeTimeBudgetExhausted means no further build and validation fits the job time limit.
	OutcomeTimeBudgetExhausted Outcome = "time-budget-exhausted"
	// OutcomeAgentImagePullFailed means the pinned model-agent image could not be pulled.
	OutcomeAgentImagePullFailed Outcome = "agent-image-pull-failed"
	// OutcomeProviderKeyMissing means the protected environment supplied no model provider credential.
	OutcomeProviderKeyMissing Outcome = "provider-key-missing"
	// OutcomeProviderUnavailable means the model provider could not be reached or failed.
	OutcomeProviderUnavailable Outcome = "provider-unavailable"
	// OutcomeProviderRefusal means the model provider refused the request.
	OutcomeProviderRefusal Outcome = "provider-refusal"
	// OutcomeValidatorUnavailable means a required validator could not run.
	OutcomeValidatorUnavailable Outcome = "validator-unavailable"
	// OutcomeApproved binds an operator approval to the proposal.
	OutcomeApproved Outcome = "approved"
	// OutcomeRejected records an operator rejection.
	OutcomeRejected Outcome = "rejected"
	// OutcomeRevisionRequested continues the repair with the remaining budget.
	OutcomeRevisionRequested Outcome = "revision-requested"
	// OutcomeDismissed suppresses future automatic repairs for the finding.
	OutcomeDismissed Outcome = "dismissed"
	// OutcomeRetryRequested starts a new linked repair with a fresh budget.
	OutcomeRetryRequested Outcome = "retry-requested"
	// OutcomeStaleBinding means the decision no longer matches its bound inputs.
	OutcomeStaleBinding Outcome = "stale-binding"
	// OutcomeExpired means the decision or its evidence expired.
	OutcomeExpired Outcome = "expired"
	// OutcomeUnauthorizedActor means the workflow was not triggered by the operator App.
	OutcomeUnauthorizedActor Outcome = "unauthorized-actor"
	// OutcomePolicyRefused means a guard such as a cooldown or attempt check declined the effect.
	OutcomePolicyRefused Outcome = "policy-refused"
	// OutcomeSkippedNoWriteCredential means the write credential is absent, so no target effect ran.
	OutcomeSkippedNoWriteCredential Outcome = "skipped-no-write-credential"
	// OutcomeWorkerError means the worker exited without a valid result envelope.
	OutcomeWorkerError Outcome = "worker-error"
	// OutcomeTimedOut means the workflow job reached its timeout.
	OutcomeTimedOut Outcome = "timed-out"
	// OutcomeInterrupted means the runner was lost before the worker reported.
	OutcomeInterrupted Outcome = "interrupted"
	// OutcomeCancelled means the workflow run was cancelled.
	OutcomeCancelled Outcome = "cancelled"
	// OutcomeUnknown means a sweep found nothing recoverable for the run.
	OutcomeUnknown Outcome = "outcome-unknown"
)

type outcomeRule struct {
	status    Status
	retryable bool
	// attempted outcomes report at least one completed repair iteration.
	attempted bool
	kinds     []Kind
}

// outcomeRules fixes each outcome's status, operator-retry eligibility,
// whether it implies a repair attempt and the kinds that may report it. A nil
// kinds slice permits every kind.
var outcomeRules = map[Outcome]outcomeRule{
	OutcomeCompleted:                {status: StatusSucceeded, kinds: []Kind{KindScan, KindClassify, KindApply, KindMeasure}},
	OutcomeAlreadyApplied:           {status: StatusSucceeded, kinds: []Kind{KindApply}},
	OutcomeScanIncomplete:           {status: StatusFailed, retryable: true, kinds: []Kind{KindScan}},
	OutcomeInventoryUnavailable:     {status: StatusFailed, retryable: true, kinds: []Kind{KindScan}},
	OutcomeStaged:                   {status: StatusSucceeded, attempted: true, kinds: []Kind{KindRepair}},
	OutcomeValidated:                {status: StatusSucceeded, attempted: true, kinds: []Kind{KindRepair}},
	OutcomeRepairEvidenceWithheld:   {status: StatusFailed, retryable: true, attempted: true, kinds: []Kind{KindRepair}},
	OutcomeNoChange:                 {status: StatusSkipped, attempted: true, kinds: []Kind{KindRepair}},
	OutcomeNoPatch:                  {status: StatusFailed, retryable: true, attempted: true, kinds: []Kind{KindRepair}},
	OutcomeValidationExhausted:      {status: StatusFailed, retryable: true, attempted: true, kinds: []Kind{KindRepair}},
	OutcomeTimeBudgetExhausted:      {status: StatusFailed, retryable: true, kinds: []Kind{KindRepair}},
	OutcomeAgentImagePullFailed:     {status: StatusFailed, retryable: true, kinds: []Kind{KindRepair, KindClassify}},
	OutcomeProviderKeyMissing:       {status: StatusFailed, retryable: true, kinds: []Kind{KindRepair, KindClassify}},
	OutcomeProviderUnavailable:      {status: StatusFailed, retryable: true, kinds: []Kind{KindScan, KindRepair, KindClassify}},
	OutcomeProviderRefusal:          {status: StatusFailed, retryable: true, kinds: []Kind{KindScan, KindRepair, KindClassify}},
	OutcomeValidatorUnavailable:     {status: StatusFailed, retryable: true, kinds: []Kind{KindRepair}},
	OutcomeApproved:                 {status: StatusSucceeded, kinds: []Kind{KindDecision}},
	OutcomeRejected:                 {status: StatusSucceeded, kinds: []Kind{KindDecision}},
	OutcomeRevisionRequested:        {status: StatusSucceeded, kinds: []Kind{KindDecision}},
	OutcomeDismissed:                {status: StatusSucceeded, kinds: []Kind{KindDecision}},
	OutcomeRetryRequested:           {status: StatusSucceeded, kinds: []Kind{KindDecision}},
	OutcomeStaleBinding:             {status: StatusFailed, kinds: []Kind{KindDecision, KindApply, KindClassify}},
	OutcomeExpired:                  {status: StatusFailed, kinds: []Kind{KindDecision, KindApply}},
	OutcomeUnauthorizedActor:        {status: StatusFailed, kinds: []Kind{KindDecision, KindApply, KindClassify}},
	OutcomePolicyRefused:            {status: StatusSkipped, kinds: []Kind{KindApply}},
	OutcomeSkippedNoWriteCredential: {status: StatusSkipped, retryable: true, kinds: []Kind{KindRepair, KindApply}},
	OutcomeWorkerError:              {status: StatusFailed, retryable: true},
	OutcomeTimedOut:                 {status: StatusFailed, retryable: true},
	OutcomeInterrupted:              {status: StatusFailed, retryable: true},
	OutcomeCancelled:                {status: StatusCancelled, retryable: true},
	OutcomeUnknown:                  {status: StatusUnknown, retryable: true},
}

// Status returns the terminal status implied by o, or "" for an unknown outcome.
func (o Outcome) Status() Status { return outcomeRules[o].status }

// Retryable reports whether an operator may retry an operation that ended with o.
// Effects with an unknown remote result are reconciled before a retry is offered.
func (o Outcome) Retryable() bool { return outcomeRules[o].retryable }

func (o Outcome) permits(kind Kind) bool {
	rule, ok := outcomeRules[o]
	if !ok {
		return false
	}

	return rule.kinds == nil || slices.Contains(rule.kinds, kind)
}

func (k Kind) valid() bool {
	switch k {
	case KindScan, KindClassify, KindRepair, KindDecision, KindApply, KindMeasure:
		return true
	default:
		return false
	}
}
