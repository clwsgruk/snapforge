package repair

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

// RequestSchemaVersion identifies a workflow repair request.
const RequestSchemaVersion = "snapforge-repair-request-v1"

var errInvalidRepairCommandInput = errors.New("invalid repair request")

// Request binds a workflow repair operation to its finding and dispatched run.
type Request struct {
	SchemaVersion   string                     `json:"schema_version"`
	OperationID     string                     `json:"operation_id"`
	Run             operation.Run              `json:"run"`
	RepairIteration int                        `json:"repair_iteration"`
	Finding         observation.Finding        `json:"finding"`
	Classification  observation.Classification `json:"classification"`
	BaseSHA         string                     `json:"base_sha"`
	FailedHeadSHA   string                     `json:"failed_head_sha,omitempty"`
	ContextRef      string                     `json:"context_ref,omitempty"`
	Guidance        string                     `json:"guidance,omitempty"`
	WorkflowPath    string                     `json:"workflow_path,omitempty"`
	Lineage         operation.Lineage          `json:"lineage,omitzero"`
	RequestID       string                     `json:"request_id,omitempty"`
}

func decodeRequest(data []byte) (Request, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var request Request
	if err := decoder.Decode(&request); err != nil {
		return Request{}, fmt.Errorf("decode repair request: %w", err)
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return Request{}, fmt.Errorf("%w: must contain one JSON value", errInvalidRepairCommandInput)
	}

	if err := request.validate(); err != nil {
		return Request{}, err
	}

	return request, nil
}

func (r Request) validate() error {
	if r.SchemaVersion != RequestSchemaVersion {
		return fmt.Errorf("%w: schema_version is invalid", errInvalidRepairCommandInput)
	}

	if !operation.ValidIdentifier(r.OperationID) || !operation.RepairProducer(r.Run.Workflow) ||
		r.Run.ID <= 0 || r.Run.Attempt <= 0 || !operation.ValidRepository(r.Run.Repository) ||
		!operation.ValidIdentifier(r.Finding.ID) || !operation.ValidRepository(r.Finding.Repository) ||
		r.RepairIteration < 0 || r.RepairIteration >= operation.MaxRepairIterations ||
		r.Classification.FindingID != "" && r.Classification.FindingID != r.Finding.ID ||
		r.BaseSHA != "" && !repairRequestGitSHA.MatchString(r.BaseSHA) ||
		r.FailedHeadSHA != "" && !repairRequestGitSHA.MatchString(r.FailedHeadSHA) {
		return fmt.Errorf("%w: identity or remaining iteration budget is invalid", errInvalidRepairCommandInput)
	}

	for _, value := range []string{r.Lineage.ParentOperationID, r.Lineage.RetryOf, r.RequestID} {
		if value != "" && !operation.ValidIdentifier(value) {
			return fmt.Errorf("%w: lineage or request identity is invalid", errInvalidRepairCommandInput)
		}
	}

	return nil
}

func (r Request) subject() operation.Subject {
	return operation.Subject{Repository: r.Finding.Repository, FindingID: r.Finding.ID}
}

// ReadWorkerRequest reads and validates one bounded private repair request.
func ReadWorkerRequest(path string) (Request, error) {
	data, err := workerprocess.ReadFile(path, operation.MaxEnvelopeBytes)
	if err != nil {
		return Request{}, fmt.Errorf("read repair request: %w", err)
	}

	return decodeRequest(data)
}
