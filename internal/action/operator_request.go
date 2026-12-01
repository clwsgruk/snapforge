package action

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

const (
	operatorRequestSchema   = "snapforge-action-request-v1"
	maxOperatorRequestBytes = 64 << 10
	// OperatorWorkflow is the workflow that produces operator action envelopes.
	OperatorWorkflow = "decision.yml"
)

// ErrOperatorRequest identifies an invalid operator action request.
var ErrOperatorRequest = errors.New("invalid action request")

// OperatorRequest is the versioned dispatch shared by worker phases.
type OperatorRequest struct {
	SchemaVersion   string            `json:"schema_version"`
	OperationID     string            `json:"operation_id"`
	RequestID       string            `json:"request_id"`
	Action          operation.Action  `json:"action"`
	SubjectID       string            `json:"subject_id"`
	ExpectedBinding string            `json:"expected_binding"`
	Guidance        string            `json:"guidance,omitempty"`
	Actor           string            `json:"actor"`
	Subject         operation.Subject `json:"subject"`
	Lineage         operation.Lineage `json:"lineage"`
}

// ReadOperatorRequest reads and validates a bounded action request file.
func ReadOperatorRequest(path string, kind operation.Kind) (OperatorRequest, error) {
	data, err := workerprocess.ReadFile(path, maxOperatorRequestBytes)
	if err != nil {
		return OperatorRequest{}, fmt.Errorf("read action request: %w", err)
	}

	return decodeOperatorRequest(data, kind)
}

func decodeOperatorRequest(data []byte, kind operation.Kind) (OperatorRequest, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var request OperatorRequest
	if err := decoder.Decode(&request); err != nil {
		return OperatorRequest{}, fmt.Errorf("%w: decode JSON: %w", ErrOperatorRequest, err)
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return OperatorRequest{}, fmt.Errorf("%w: must contain one JSON value", ErrOperatorRequest)
	}

	if request.SchemaVersion != operatorRequestSchema {
		return OperatorRequest{}, fmt.Errorf("%w: unsupported schema_version", ErrOperatorRequest)
	}

	id, err := operation.IDForRequest(kind, request.RequestID)

	intent := operation.NewIntent(request.Action, request.SubjectID, request.ExpectedBinding, request.Guidance)
	if err != nil || request.OperationID != id || intent.Validate(kind) != nil ||
		!operation.IsDiagnostic(request.Guidance) || !operation.ValidOperator(request.Actor) ||
		!operation.ValidRepository(request.Subject.Repository) {
		return OperatorRequest{}, fmt.Errorf("%w: operation, intent, actor, or target repository", ErrOperatorRequest)
	}

	for _, value := range []string{
		request.Subject.FindingID, request.Subject.ProposalID, request.Subject.ActionID,
		request.Lineage.ParentOperationID, request.Lineage.RetryOf,
	} {
		if value != "" && !operation.ValidIdentifier(value) {
			return OperatorRequest{}, fmt.Errorf("%w: subject or lineage identifier", ErrOperatorRequest)
		}
	}

	return request, nil
}

// ValidateOperatorRun checks the caller workflow of a grouped action command.
// Historical standalone apply runs may still identify their original workflow.
func ValidateOperatorRun(run operation.Run, kind operation.Kind) error {
	if run.Workflow != OperatorWorkflow && (kind != operation.KindApply || run.Workflow != "apply.yml") {
		return fmt.Errorf("%w: invalid producer workflow", ErrOperatorRequest)
	}

	return nil
}
