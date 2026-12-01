package operation

import (
	"fmt"
	"strconv"
	"strings"
)

// RunNameBinding is the typed identity encoded by an Actions display title.
type RunNameBinding struct {
	OperationID     string
	RepairIteration int
	Subject         Subject
	Lineage         Lineage
	RequestID       string
	Actor           string
	IntentDigest    string
}

type runNameField struct {
	name     string
	kind     string
	required bool
}

const automaticEffectTitle Kind = "auto-apply"

var runNameFields = map[Kind][]runNameField{
	KindScan: {
		{name: "request", kind: "id", required: true},
		{name: "actor", kind: "actor", required: true},
	},
	KindClassify: {
		{name: "op", kind: "id", required: true},
		{name: "repo", kind: "repository", required: true},
		{name: "finding", kind: "id", required: true},
	},
	KindRepair: {
		{name: "op", kind: "id", required: true},
		{name: "repo", kind: "repository", required: true},
		{name: "finding", kind: "id", required: true},
		{name: "parent", kind: "id"},
		{name: "retry", kind: "id"},
		{name: "iteration", kind: "iteration", required: true},
		{name: "request", kind: "id"},
	},
	automaticEffectTitle: {
		{name: "op", kind: "id", required: true},
		{name: "repo", kind: "repository", required: true},
		{name: "finding", kind: "id", required: true},
		{name: "action", kind: "id", required: true},
		{name: "request", kind: "id", required: true},
		{name: "parent", kind: "id", required: true},
		{name: "intent", kind: "intent", required: true},
	},
	KindDecision: decisionRunNameFields(),
	KindApply:    decisionRunNameFields(),
	KindSweep: {
		{name: "op", kind: "id", required: true},
		{name: "repo", kind: "repository"},
		{name: "finding", kind: "id"},
		{name: "proposal", kind: "id"},
		{name: "action", kind: "id"},
		{name: "request", kind: "id"},
		{name: "parent", kind: "id"},
		{name: "retry", kind: "id"},
	},
}

func decisionRunNameFields() []runNameField {
	return []runNameField{
		{name: "op", kind: "id", required: true},
		{name: "repo", kind: "repository", required: true},
		{name: "finding", kind: "id"},
		{name: "proposal", kind: "id"},
		{name: "action", kind: "id"},
		{name: "request", kind: "id", required: true},
		{name: "parent", kind: "id"},
		{name: "retry", kind: "id"},
		{name: "actor", kind: "actor", required: true},
		{name: "intent", kind: "intent", required: true},
	}
}

// ParseRunName enforces each kind's complete field set in canonical order.
// Optional fields use '-' when empty.
func ParseRunName(title string, kind Kind) (RunNameBinding, error) {
	fields := runNameFields[kind]

	prefix := runNamePrefix(kind)
	if len(fields) == 0 || !strings.HasPrefix(title, prefix) {
		return RunNameBinding{}, fmt.Errorf("%w: display_title does not have the required run-name prefix", ErrInvalid)
	}

	parts := strings.Split(strings.TrimPrefix(title, prefix), ";")

	if len(parts) != len(fields) {
		return RunNameBinding{}, fmt.Errorf("%w: run-name has %d fields, want %d", ErrInvalid, len(parts), len(fields))
	}

	var binding RunNameBinding

	for index, field := range fields {
		key, value, ok := strings.Cut(parts[index], "=")
		if !ok || key != field.name || value == "" {
			return RunNameBinding{}, fmt.Errorf("%w: run-name field %d must be %s", ErrInvalid, index+1, field.name)
		}

		if err := field.validate(value); err != nil {
			return RunNameBinding{}, err
		}

		if value == "-" {
			continue
		}

		switch field.name {
		case "op":
			binding.OperationID = value
		case "repo":
			binding.Subject.Repository = value
		case "finding":
			binding.Subject.FindingID = value
		case "proposal":
			binding.Subject.ProposalID = value
		case "action":
			binding.Subject.ActionID = value
		case "request":
			binding.RequestID = value
		case "parent":
			binding.Lineage.ParentOperationID = value
		case "retry":
			binding.Lineage.RetryOf = value
		case "actor":
			binding.Actor = value
		case "intent":
			binding.IntentDigest = value
		case "iteration":
			binding.RepairIteration = int(value[0] - '0')
		}
	}

	return binding, nil
}

// AutomaticRepairRunName formats the title emitted by an initial automatic
// repair dispatch, with no parent operation, operator request or used budget.
func AutomaticRepairRunName(operationID string, subject Subject) (string, error) {
	return RepairRunName(RunNameBinding{OperationID: operationID, Subject: subject})
}

// RepairRunName formats the canonical title of an automatic or operator repair.
// Optional binding fields use the same empty marker as the workflow.
func RepairRunName(binding RunNameBinding) (string, error) {
	return formatRunName(KindRepair, map[string]string{
		"op": binding.OperationID, "repo": binding.Subject.Repository, "finding": binding.Subject.FindingID,
		"parent": binding.Lineage.ParentOperationID, "retry": binding.Lineage.RetryOf,
		"iteration": strconv.Itoa(binding.RepairIteration), "request": binding.RequestID,
	})
}

// ClassificationRunName formats a classification reservation's Actions title.
func ClassificationRunName(operationID string, subject Subject) (string, error) {
	return formatRunName(KindClassify, map[string]string{
		"op": operationID, "repo": subject.Repository, "finding": subject.FindingID,
	})
}

func runNamePrefix(kind Kind) string { return "snapforge:" + string(kind) + ":" }

func (f runNameField) validate(value string) error {
	if value == "-" {
		if f.required {
			return fmt.Errorf("%w: run-name %s is required", ErrInvalid, f.name)
		}

		return nil
	}

	var valid bool

	switch f.kind {
	case "id":
		valid = ValidIdentifier(value)
	case "repository":
		valid = ValidRepository(value)
	case "iteration":
		valid = validRunNameIteration(value)
	case "intent":
		valid = ValidIntentDigest(value)
	case "actor":
		valid = ValidOperator(value)
	}

	if !valid {
		return fmt.Errorf("%w: run-name %s %s is invalid", ErrInvalid, f.name, f.kind)
	}

	return nil
}

func formatRunName(kind Kind, values map[string]string) (string, error) {
	fields := runNameFields[kind]
	parts := make([]string, 0, len(fields))

	for _, field := range fields {
		value := values[field.name]
		if value == "" {
			value = "-"
		}

		if err := field.validate(value); err != nil {
			return "", err
		}

		parts = append(parts, field.name+"="+value)
	}

	return runNamePrefix(kind) + strings.Join(parts, ";"), nil
}

func validRunNameIteration(value string) bool {
	return len(value) == 1 && value[0] >= '0' && value[0] <= '0'+MaxRepairIterations
}
