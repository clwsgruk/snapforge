package operation

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

// Action is an allowlisted operator action dispatched by the dashboard.
type Action string

const (
	// ActionScan requests a monitor workflow run.
	ActionScan Action = "scan-now"
	// ActionApprove approves the exact staged proposal for a pull request.
	ActionApprove Action = "approve"
	// ActionReject rejects the exact staged proposal.
	ActionReject Action = "reject"
	// ActionRevise requests another repair iteration with operator guidance.
	ActionRevise Action = "revise"
	// ActionRetry starts a linked repair with a fresh iteration budget.
	ActionRetry Action = "retry"
	// ActionRerun reruns a bound failed workflow attempt.
	ActionRerun Action = "rerun"
	// ActionCancel cancels a bound in-progress workflow run.
	ActionCancel Action = "cancel"
	// ActionNotify posts a participation-guarded FYI comment.
	ActionNotify Action = "notify"
)

// OperatorActor is the only configured human actor accepted in decision and
// apply run names. The publisher maintains the same allowlist independently.
const OperatorActor = "jnsgruk"

// OperatorBot is the only GitHub actor allowed to trigger decision and apply.
const OperatorBot = "snapforge-operator[bot]"

// ValidIdentifier reports whether value uses the operation identifier alphabet.
func ValidIdentifier(value string) bool { return identifier.MatchString(value) }

// ValidRepository reports whether value is an owner/name repository identifier.
func ValidRepository(value string) bool { return repository.MatchString(value) }

// ValidOperator reports whether actor is in the publisher's operator allowlist.
func ValidOperator(actor string) bool {
	return actor == OperatorActor && actorHandle.MatchString(actor)
}

// ValidAction reports whether action is one of the fixed dashboard controls.
func ValidAction(action Action) bool {
	switch action {
	case ActionScan, ActionApprove, ActionReject, ActionRevise, ActionRetry, ActionRerun, ActionCancel, ActionNotify:
		return true
	default:
		return false
	}
}

// DecisionAction reports whether action is dispatched to decision.yml rather
// than directly to monitor.yml.
func DecisionAction(action Action) bool { return ValidAction(action) && action != ActionScan }

// ApplyAction reports whether an approved decision has a guarded target effect
// that must run in apply.yml after the decision is durable.
func ApplyAction(action Action) bool {
	switch action {
	case ActionApprove, ActionRerun, ActionCancel, ActionNotify:
		return true
	default:
		return false
	}
}

// IDForRequest returns the deterministic operation identity used when
// a request is dispatched again after a lost response.
func IDForRequest(kind Kind, requestID string) (string, error) {
	if kind != KindDecision && kind != KindApply {
		return "", fmt.Errorf("%w: request operations must be decision or apply", ErrInvalid)
	}

	id := "op-" + string(kind) + "-" + requestID
	if !ValidIdentifier(requestID) || !ValidIdentifier(id) {
		return "", fmt.Errorf("%w: request_id %q cannot form an operation identity", ErrInvalid, requestID)
	}

	return id, nil
}

// RequestEventID derives a fresh transition identity for one request operation
// and run attempt. Replays of that attempt deduplicate; a later attempt cannot
// replace an already terminal operation in the ledger.
func RequestEventID(kind Kind, operationID string, run Run) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		string(kind), operationID, run.Repository, run.Workflow, strconv.FormatInt(run.ID, 10), strconv.Itoa(run.Attempt),
	}, "\x00")))

	return "evt-" + hex.EncodeToString(sum[:16])
}

// DecisionRunName builds the canonical decision/apply display title consumed by
// the publisher. Every optional field is present with '-' as its empty marker.
func DecisionRunName(kind Kind, subject Subject, lineage Lineage, requestID, actor, intentDigest string) (string, error) {
	if kind != KindDecision && kind != KindApply {
		return "", fmt.Errorf("%w: run name kind must be decision or apply", ErrInvalid)
	}

	operationID, err := IDForRequest(kind, requestID)
	if err != nil {
		return "", err
	}

	fields := []struct {
		name     string
		value    string
		required bool
		id       bool
	}{
		{name: "op", value: operationID, required: true, id: true},
		{name: "repo", value: subject.Repository, required: true},
		{name: "finding", value: subject.FindingID, id: true},
		{name: "proposal", value: subject.ProposalID, id: true},
		{name: "action", value: subject.ActionID, id: true},
		{name: "request", value: requestID, required: true, id: true},
		{name: "parent", value: lineage.ParentOperationID, id: true},
		{name: "retry", value: lineage.RetryOf, id: true},
		{name: "actor", value: actor, required: true},
		{name: "intent", value: intentDigest, required: true},
	}

	parts := make([]string, 0, len(fields))
	for _, field := range fields {
		value := field.value
		if value == "" {
			if field.required {
				return "", fmt.Errorf("%w: run-name %s is required", ErrInvalid, field.name)
			}

			value = "-"
		}

		if field.name == "repo" && value != "-" && !ValidRepository(value) {
			return "", fmt.Errorf("%w: run-name repository is invalid", ErrInvalid)
		}

		if field.id && value != "-" && !ValidIdentifier(value) {
			return "", fmt.Errorf("%w: run-name %s id is invalid", ErrInvalid, field.name)
		}

		parts = append(parts, field.name+"="+value)
	}

	if !ValidOperator(actor) {
		return "", fmt.Errorf("%w: run-name actor is not an allowed operator", ErrInvalid)
	}

	if !ValidIntentDigest(intentDigest) {
		return "", fmt.Errorf("%w: run-name intent digest is invalid", ErrInvalid)
	}

	return "snapforge:" + string(kind) + ":" + strings.Join(parts, ";"), nil
}

// RepairIDForRequest returns the reserved child identity for a revision or retry.
func RepairIDForRequest(action Action, requestID string) (string, error) {
	var prefix string

	switch action {
	case ActionRevise:
		prefix = "op-repair-revision-"
	case ActionRetry:
		prefix = "op-repair-retry-"
	default:
		return "", fmt.Errorf("%w: repair request requires revision or retry", ErrInvalid)
	}

	id := prefix + requestID
	if !ValidIdentifier(requestID) || !ValidIdentifier(id) {
		return "", fmt.Errorf("%w: request_id cannot form a repair identity", ErrInvalid)
	}

	return id, nil
}
