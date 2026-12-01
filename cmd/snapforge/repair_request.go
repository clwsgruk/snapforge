package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

const repairRequestSchemaVersion = "snapforge-repair-request-v1"

var (
	repairCommandIdentifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
	repairCommandRepository = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	repairCommandBaseSHA    = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

type repairCommandRequest struct {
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

func decodeRepairCommandRequest(data []byte) (repairCommandRequest, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var request repairCommandRequest
	if err := decoder.Decode(&request); err != nil {
		return repairCommandRequest{}, fmt.Errorf("decode repair request: %w", err)
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return repairCommandRequest{}, fmt.Errorf("%w: must contain one JSON value", errInvalidRepairCommandInput)
	}

	if request.SchemaVersion != repairRequestSchemaVersion {
		return repairCommandRequest{}, fmt.Errorf("%w: schema_version is invalid", errInvalidRepairCommandInput)
	}

	if !repairCommandIdentifier.MatchString(request.OperationID) || request.Run.Workflow != "repair.yml" ||
		request.Run.ID <= 0 || request.Run.Attempt <= 0 || !repairCommandRepository.MatchString(request.Run.Repository) ||
		!repairCommandIdentifier.MatchString(request.Finding.ID) || !repairCommandRepository.MatchString(request.Finding.Repository) ||
		request.RepairIteration < 0 || request.RepairIteration >= operation.MaxRepairIterations ||
		request.Classification.FindingID != "" && request.Classification.FindingID != request.Finding.ID ||
		request.BaseSHA != "" && !repairCommandBaseSHA.MatchString(request.BaseSHA) ||
		request.FailedHeadSHA != "" && !repairCommandBaseSHA.MatchString(request.FailedHeadSHA) {
		return repairCommandRequest{}, fmt.Errorf("%w: identity or remaining iteration budget is invalid", errInvalidRepairCommandInput)
	}

	for _, value := range []string{request.Lineage.ParentOperationID, request.Lineage.RetryOf, request.RequestID} {
		if value != "" && !repairCommandIdentifier.MatchString(value) {
			return repairCommandRequest{}, fmt.Errorf("%w: lineage or request identity is invalid", errInvalidRepairCommandInput)
		}
	}

	return request, nil
}

func (r repairCommandRequest) subject() operation.Subject {
	return operation.Subject{Repository: r.Finding.Repository, FindingID: r.Finding.ID}
}
