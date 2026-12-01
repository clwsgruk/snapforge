package repair

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

// Preparation binds workflow dispatch inputs to the private repair request and
// validates the budget against the clock captured before runner setup.
type Preparation struct {
	Request           Request
	EvidenceJSON      string
	UsedIterations    string
	StartedAt         string
	TimeBudget        string
	ValidationReserve string
	OutputPath        string
	GitHubOutput      string
}

// Write validates dispatch inputs, writes the private request, and reports the
// setup-inclusive deadline and validation reserve after the request is durable.
func (p Preparation) Write(now time.Time) error {
	request, err := p.request()
	if err != nil {
		return err
	}

	deadline, reserve, err := p.budget(now)
	if err != nil {
		return err
	}

	if err := workerprocess.WriteFile(p.OutputPath, request); err != nil {
		return err
	}

	return workerprocess.AppendGitHubOutputs(p.GitHubOutput, map[string]string{
		"deadline": deadline.UTC().Format(time.RFC3339), "validation-reserve": reserve.String(),
	})
}

func (p Preparation) request() ([]byte, error) {
	iteration, err := strconv.Atoi(p.UsedIterations)
	if err != nil || strconv.Itoa(iteration) != p.UsedIterations {
		return nil, fmt.Errorf("%w: iteration is not a decimal count", errInvalidRepairCommandInput)
	}

	evidence, err := prepareEvidence(p.EvidenceJSON)
	if err != nil {
		return nil, err
	}

	request := p.Request
	request.SchemaVersion = RequestSchemaVersion
	request.RepairIteration = iteration
	request.Finding.Status = observation.FindingOpen
	request.Classification.FindingID = request.Finding.ID
	request.Classification.Evidence = evidence
	request.Classification.Disposition = observation.NonTransient
	request.Classification.Confidence = 1
	request.Classification.Authoritative = true
	request.Lineage.ParentOperationID = optionalDispatchID(request.Lineage.ParentOperationID)
	request.Lineage.RetryOf = optionalDispatchID(request.Lineage.RetryOf)
	request.RequestID = optionalDispatchID(request.RequestID)

	if err := request.validate(); err != nil {
		return nil, err
	}

	data, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("encode repair request: %w", err)
	}

	if len(data) > operation.MaxEnvelopeBytes {
		return nil, fmt.Errorf("%w: dispatch exceeds the request size limit", errInvalidRepairCommandInput)
	}

	return data, nil
}

func prepareEvidence(value string) ([]string, error) {
	var lines []*string

	if len(value) > operation.MaxEnvelopeBytes {
		return nil, fmt.Errorf("%w: classification evidence exceeds the request size limit", errInvalidRepairCommandInput)
	}

	if err := json.Unmarshal([]byte(value), &lines); err != nil || lines == nil {
		return nil, fmt.Errorf("%w: classification evidence must be a JSON array of strings", errInvalidRepairCommandInput)
	}

	evidence := make([]string, len(lines))
	for index, line := range lines {
		if line == nil {
			return nil, fmt.Errorf("%w: classification evidence must contain only strings", errInvalidRepairCommandInput)
		}

		evidence[index] = *line
	}

	return evidence, nil
}

func optionalDispatchID(value string) string {
	if value == "-" {
		return ""
	}

	return value
}

func (p Preparation) budget(now time.Time) (time.Time, time.Duration, error) {
	minutes, err := strconv.Atoi(p.TimeBudget)
	if err != nil || strconv.Itoa(minutes) != p.TimeBudget || minutes < 1 || minutes > 300 {
		return time.Time{}, 0, fmt.Errorf("%w: time budget must be between 1 and 300 minutes", ErrWorkerConfiguration)
	}

	reserve, err := strconv.Atoi(p.ValidationReserve)
	if err != nil || strconv.Itoa(reserve) != p.ValidationReserve || reserve < 1 || reserve >= minutes {
		return time.Time{}, 0, fmt.Errorf("%w: validation reserve must be positive and smaller than the time budget", ErrWorkerConfiguration)
	}

	if p.StartedAt != "" {
		now, err = time.Parse(time.RFC3339, p.StartedAt)
		if err != nil {
			return time.Time{}, 0, fmt.Errorf("%w: --started-at must be RFC3339", ErrWorkerConfiguration)
		}
	}

	return now.Add(time.Duration(minutes) * time.Minute), time.Duration(reserve) * time.Minute, nil
}
