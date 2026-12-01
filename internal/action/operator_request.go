package action

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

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

// WriteOperatorRequest validates and atomically writes the private request used
// by execution and normalization.
func WriteOperatorRequest(path string, request OperatorRequest, kind operation.Kind) error {
	request.SchemaVersion = operatorRequestSchema
	if err := request.validate(kind); err != nil {
		return err
	}

	data, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("encode action request: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create action request directory: %w", err)
	}

	return workerprocess.WriteFile(path, append(data, '\n'))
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

	if err := request.validate(kind); err != nil {
		return OperatorRequest{}, err
	}

	return request, nil
}

func (r OperatorRequest) validate(kind operation.Kind) error {
	if r.SchemaVersion != operatorRequestSchema {
		return fmt.Errorf("%w: unsupported schema_version", ErrOperatorRequest)
	}

	id, err := operation.IDForRequest(kind, r.RequestID)

	intent := r.intent()
	if err != nil || r.OperationID != id || intent.Validate(kind) != nil ||
		!operation.IsDiagnostic(r.Guidance) || !operation.ValidOperator(r.Actor) ||
		!operation.ValidRepository(r.Subject.Repository) {
		return fmt.Errorf("%w: operation, intent, actor, or target repository", ErrOperatorRequest)
	}

	for _, value := range []string{
		r.Subject.FindingID, r.Subject.ProposalID, r.Subject.ActionID,
		r.Lineage.ParentOperationID, r.Lineage.RetryOf,
	} {
		if value != "" && !operation.ValidIdentifier(value) {
			return fmt.Errorf("%w: subject or lineage identifier", ErrOperatorRequest)
		}
	}

	return nil
}

func (r OperatorRequest) intent() operation.Intent {
	return operation.NewIntent(r.Action, r.SubjectID, r.ExpectedBinding, r.Guidance)
}

// ValidateOperatorRun checks the caller workflow of a grouped action command.
// Historical standalone apply runs may still identify their original workflow.
func ValidateOperatorRun(run operation.Run, kind operation.Kind) error {
	if run.Workflow != OperatorWorkflow && (kind != operation.KindApply || run.Workflow != "apply.yml") {
		return fmt.Errorf("%w: invalid producer workflow", ErrOperatorRequest)
	}

	return nil
}
