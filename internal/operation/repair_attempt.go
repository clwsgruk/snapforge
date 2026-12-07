package operation

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// RepairAttemptOutcome describes the worker result of a single iteration.
// Rejection can precede a later accepted candidate in the same repair.
type RepairAttemptOutcome string

// RepairAttemptRejected is a validator rejection of one candidate.
const RepairAttemptRejected RepairAttemptOutcome = "rejected"

// RepairAttemptSummary is the redacted, bounded record for one repair iteration.
type RepairAttemptSummary struct {
	Iteration   int                      `json:"iteration"`
	Outcome     RepairAttemptOutcome     `json:"outcome"`
	Agent       RepairAgentStats         `json:"agent"`
	StartedAt   time.Time                `json:"started_at"`
	CompletedAt time.Time                `json:"completed_at"`
	PatchDigest string                   `json:"patch_digest,omitempty"`
	Validators  []RepairValidatorSummary `json:"validators,omitempty"`
}

// RepairValidatorSummary names a parity check and its redacted result.
type RepairValidatorSummary struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Diagnostic string `json:"diagnostic,omitempty"`
}

func (e Envelope) validateRepairAttempts(p *problems) {
	if e.Outcome == OutcomeNoChange {
		p.check(strings.TrimSpace(e.Reason) != "" && len(e.RepairAttempts) > 0, "no-change requires a summary and a completed repair attempt")
	}

	if e.RepairAttempts == nil {
		return
	}

	p.check(e.Kind == KindRepair && e.Run != nil && RepairProducer(e.Run.Workflow) &&
		e.RecordedBy == nil && e.Status.Terminal() && summarizableRepairOutcome(e.Outcome),
		"repair_attempts requires a terminal repair worker result")
	p.check(len(e.RepairAttempts) > 0 && len(e.RepairAttempts) <= MaxRepairIterations && len(e.RepairAttempts) <= e.RepairIteration,
		"repair_attempts exceeds the repair iteration budget")

	var previous time.Time

	for index, attempt := range e.RepairAttempts {
		field := fmt.Sprintf("repair_attempts[%d]", index)
		p.check(attempt.Iteration == e.RepairIteration-len(e.RepairAttempts)+index+1 && attempt.Iteration > 0,
			"%s.iteration must be in the contiguous suffix of completed iterations", field)
		p.check(!attempt.StartedAt.IsZero() && !attempt.CompletedAt.IsZero() &&
			!attempt.StartedAt.Before(previous) && !attempt.CompletedAt.Before(attempt.StartedAt) && !attempt.CompletedAt.After(e.OccurredAt),
			"%s must have ordered timestamps within the receipt", field)
		previous = attempt.CompletedAt

		if index != len(e.RepairAttempts)-1 {
			p.check(attempt.Outcome == RepairAttemptRejected, "%s must report a rejection before another iteration", field)
		} else {
			p.check(matchesLastRepairOutcome(attempt.Outcome, e.Outcome), "%s does not match the repair outcome", field)
		}

		attempt.validate(p, field)
	}

	for _, ref := range e.Evidence {
		p.check(ref.Kind == "repair-candidate" && e.Outcome == OutcomeValidated && e.Run != nil && ref.RunID == e.Run.ID && ref.RunAttempt == e.Run.Attempt && ref.Redacted,
			"repair attempt evidence must identify this validated candidate")
	}
}

func (a RepairAttemptSummary) validate(p *problems, field string) {
	p.check(IsDiagnostic(a.Agent.Model), "%s.agent.model must be redacted, bounded text", field)
	p.check(a.Agent.InputTokens >= 0 && a.Agent.OutputTokens >= 0 && a.Agent.RunnerSeconds >= 0,
		"%s.agent token counts and runner seconds must be non-negative", field)
	p.check(a.PatchDigest == "" || digest.MatchString(a.PatchDigest), "%s.patch_digest is invalid", field)

	required := RequiredRepairValidators()
	p.check(len(a.Validators) <= len(required), "%s has too many validators", field)

	seen := make(map[string]bool)
	hasRejection := false

	for _, v := range a.Validators {
		p.check(slices.Contains(required, v.Name) && !seen[v.Name], "%s has an unknown or duplicate validator", field)
		seen[v.Name] = true
		p.check(v.Status == "passed" || v.Status == "failed" || v.Status == "unavailable", "%s validator status is invalid", field)
		p.check(IsDiagnostic(v.Diagnostic), "%s validator diagnostic must be redacted, bounded text", field)
		hasRejection = hasRejection || v.Status == "failed"
	}

	switch a.Outcome {
	case RepairAttemptOutcome(OutcomeValidated):
		p.check(len(seen) == len(required) && a.PatchDigest != "" && a.Agent.Model != "" &&
			!slices.ContainsFunc(a.Validators, func(v RepairValidatorSummary) bool { return v.Status != "passed" }),
			"%s requires a model, patch and a passed parity suite", field)
	case RepairAttemptRejected:
		p.check(hasRejection && a.PatchDigest != "", "%s requires a patch and a rejecting validator", field)
	case RepairAttemptOutcome(OutcomeNoChange), RepairAttemptOutcome(OutcomeNoPatch), RepairAttemptOutcome(OutcomeRepairEvidenceWithheld), RepairAttemptOutcome(OutcomeProviderUnavailable), RepairAttemptOutcome(OutcomeProviderRefusal):
		p.check(a.PatchDigest == "" && len(a.Validators) == 0, "%s cannot report a candidate or validator outcome", field)
	}
}

func summarizableRepairOutcome(outcome Outcome) bool {
	switch outcome {
	case OutcomeValidated, OutcomeNoChange, OutcomeNoPatch, OutcomeValidationExhausted, OutcomeTimeBudgetExhausted,
		OutcomeValidatorUnavailable, OutcomeProviderUnavailable, OutcomeProviderRefusal, OutcomeRepairEvidenceWithheld:
		return true
	default:
		return false
	}
}

func matchesLastRepairOutcome(attempt RepairAttemptOutcome, outcome Outcome) bool {
	if attempt == RepairAttemptRejected {
		return outcome == OutcomeValidationExhausted || outcome == OutcomeTimeBudgetExhausted
	}

	return outcome != OutcomeValidationExhausted && RepairAttemptOutcome(outcome) == attempt
}
