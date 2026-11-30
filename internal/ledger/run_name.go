package ledger

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/clwsgruk/snapforge/internal/operation"
)

type runNameBinding struct {
	OperationID     string
	RepairIteration int
	Subject         operation.Subject
	Lineage         operation.Lineage
	RequestID       string
	Actor           string
	IntentDigest    string
}

type runNameField struct {
	name     string
	kind     string
	required bool
}

var (
	// operatorHandles is the server-verified human operator allowlist.
	operatorHandles = map[string]bool{"jnsgruk": true}
	repairIteration = regexp.MustCompile(`^[0-3]$`)

	runNameFields = map[operation.Kind][]runNameField{
		operation.KindScan: {
			{name: "request", kind: "id", required: true},
			{name: "actor", kind: "actor", required: true},
		},
		operation.KindClassify: {
			{name: "op", kind: "id", required: true},
			{name: "repo", kind: "repository", required: true},
			{name: "finding", kind: "id", required: true},
		},
		operation.KindRepair: {
			{name: "op", kind: "id", required: true},
			{name: "repo", kind: "repository", required: true},
			{name: "finding", kind: "id", required: true},
			{name: "parent", kind: "id"},
			{name: "retry", kind: "id"},
			{name: "iteration", kind: "iteration", required: true},
			{name: "request", kind: "id"},
		},
		operation.KindDecision: decisionRunNameFields(),
		operation.KindApply:    decisionRunNameFields(),
		operation.KindSweep: {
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
)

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

// parseRunName enforces each kind's complete field set in canonical order.
// Optional fields are present with '-' rather than omitted, preventing injected
// or reordered dispatch bindings.
func parseRunName(title string, kind operation.Kind) (runNameBinding, error) {
	fields := runNameFields[kind]

	prefix := "snapforge:" + string(kind) + ":"
	if len(fields) == 0 || !strings.HasPrefix(title, prefix) {
		return runNameBinding{}, fmt.Errorf("%w: display_title does not have the required run-name prefix", ErrArtifactBinding)
	}

	parts := strings.Split(strings.TrimPrefix(title, prefix), ";")
	if kind == operation.KindRepair && len(parts) == len(fields)-1 {
		parts = append(parts, "request=-")
	}

	if len(parts) != len(fields) {
		return runNameBinding{}, fmt.Errorf("%w: run-name has %d fields, want %d", ErrArtifactBinding, len(parts), len(fields))
	}

	var binding runNameBinding

	for index, field := range fields {
		key, value, ok := strings.Cut(parts[index], "=")
		if !ok || key != field.name || value == "" {
			return runNameBinding{}, fmt.Errorf("%w: run-name field %d must be %s", ErrArtifactBinding, index+1, field.name)
		}

		if value == "-" {
			if field.required {
				return runNameBinding{}, fmt.Errorf("%w: run-name %s is required", ErrArtifactBinding, field.name)
			}

			continue
		}

		switch field.kind {
		case "id":
			if !recordComponent.MatchString(value) {
				return runNameBinding{}, fmt.Errorf("%w: run-name %s id is invalid", ErrArtifactBinding, field.name)
			}
		case "repository":
			if !quarantineRepository.MatchString(value) {
				return runNameBinding{}, fmt.Errorf("%w: run-name repository is invalid", ErrArtifactBinding)
			}
		case "iteration":
			if !repairIteration.MatchString(value) {
				return runNameBinding{}, fmt.Errorf("%w: run-name iteration must be one digit from 0 to 3", ErrArtifactBinding)
			}

			binding.RepairIteration = int(value[0] - '0')
		case "intent":
			if !operation.ValidIntentDigest(value) {
				return runNameBinding{}, fmt.Errorf("%w: run-name intent digest is invalid", ErrArtifactBinding)
			}
		case "actor":
			if !operatorHandles[value] || !quarantineActor.MatchString(value) {
				return runNameBinding{}, fmt.Errorf("%w: run-name actor is not an allowed operator", ErrArtifactBinding)
			}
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
		}
	}

	return binding, nil
}

func auditActorForRun(run ActionsRun) string {
	kind, err := kindForWorkflow(run.Workflow)
	if err != nil {
		return run.TriggeringActor
	}

	if kind == operation.KindDecision || kind == operation.KindApply || operatorScan(run) {
		binding, err := parseRunName(run.DisplayTitle, kind)
		if err == nil {
			return binding.Actor
		}
	}

	return run.TriggeringActor
}

func operatorScan(run ActionsRun) bool {
	return run.Workflow == "monitor.yml" && run.Event == "workflow_dispatch" &&
		run.Actor == operation.OperatorBot && run.ActorID == 363122711 &&
		strings.HasPrefix(run.DisplayTitle, "snapforge:scan:")
}
