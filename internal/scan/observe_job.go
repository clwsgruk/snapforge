package scan

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/triage"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

const (
	maxScanReads       = 2000
	maxRepositoryReads = 64
	scanTimeout        = 8 * time.Minute
	repositoryTimeout  = time.Minute
)

var (
	errReadBudget     = errors.New("scan read budget exhausted")
	errPinUnavailable = errors.New("immutable inventory could not be fetched, persisted or restored. Start a fresh scan")
	errPinUnreadable  = errors.New("could not read the immutable inventory. Start a fresh scan")
	errScanWorkflow   = errors.New("single-job scan requires the monitor.yaml workflow")
)

// ObserveJob writes one terminal scan envelope and bounded repository members.
type ObserveJob struct {
	Run          operation.Run
	RequestID    string
	Inventory    string
	PinOutcome   operation.StepOutcome
	OutputDir    string
	GitHubOutput string
}

// RunJob collects pinned repositories serially. Individual acquisition or
// validation failures produce incomplete coverage without blocking siblings.
func (j ObserveJob) RunJob(ctx context.Context, open func() (Gateway, error), now func() time.Time) error {
	if j.Run.Workflow != operation.MonitorWorkflow {
		return errScanWorkflow
	}

	result := operation.ScanResult{
		ID:                   operation.ScanIDForRun(j.Run.ID),
		Inventory:            operation.ScanInventory{Source: DefaultInventorySource},
		ExpectedRepositories: []string{},
		Repositories:         []operation.ScanRepositoryRef{},
	}

	pin, err := j.loadPin()
	if err != nil {
		return j.writeResult(result, operation.OutcomeInventoryUnavailable, err.Error(), now())
	}

	result.Inventory = pin.Inventory
	result.ExpectedRepositories = pin.Repositories

	client, err := open()
	if err != nil {
		return j.writeResult(result, operation.OutcomeScanIncomplete, "could not open GitHub client for repository collection", now())
	}

	ctx, cancel := context.WithTimeout(ctx, scanTimeout)
	defer cancel()

	if err := j.collect(ctx, client, &result, now); err != nil {
		return err
	}

	if result.CoverageComplete() {
		return j.writeResult(result, operation.OutcomeCompleted, "", now())
	}

	return j.writeResult(result, operation.OutcomeScanIncomplete, "one or more repository observations are missing or incomplete", now())
}

func (j ObserveJob) loadPin() (databranch.ScanInventoryPin, error) {
	if j.PinOutcome != operation.StepSuccess {
		return databranch.ScanInventoryPin{}, errPinUnavailable
	}

	data, err := workerprocess.ReadFile(j.Inventory, databranch.MaxScanInventoryBytes)
	if err != nil {
		return databranch.ScanInventoryPin{}, errPinUnreadable
	}

	pin, err := databranch.DecodeScanInventory(data, j.Run.ID)
	if err != nil {
		return databranch.ScanInventoryPin{}, errPinUnreadable
	}

	return pin, nil
}

func (j ObserveJob) collect(ctx context.Context, client Gateway, result *operation.ScanResult, now func() time.Time) error {
	gateway := &scanReadBudget{Gateway: client, remaining: maxScanReads}
	service := &Service{github: gateway, now: now}
	classifier := triage.New(triage.Registry(), nil)
	options := (Options{}).withDefaults()

	for _, name := range result.ExpectedRepositories {
		if ctx.Err() != nil || gateway.remaining == 0 {
			break
		}

		gateway.repositoryRemaining = maxRepositoryReads
		repoCtx, cancel := context.WithTimeout(ctx, repositoryTimeout)

		item := service.collectRepositoryResult(repoCtx, options, classifier, name, "scan:"+result.ID+":"+name)
		if repoCtx.Err() != nil {
			markRepositoryIncomplete(&item, "repository observation exceeded the collection deadline")
		}

		cancel()

		if gateway.exhausted {
			markRepositoryIncomplete(&item, "repository observation exceeded the GitHub read budget")

			gateway.exhausted = false
		}

		ref, content, err := prepareScanRepository(item)
		if err != nil {
			return err
		}

		if err := workerprocess.WriteFile(filepath.Join(j.OutputDir, filepath.FromSlash(ref.Path())), content); err != nil {
			return err
		}

		result.Repositories = append(result.Repositories, ref)
	}

	return nil
}

func prepareScanRepository(item RepositoryResult) (operation.ScanRepositoryRef, []byte, error) {
	projected, err := projectRepository(item)
	if err == nil {
		ref, content, encodeErr := operation.EncodeScanRepository(projected, item.CollectedAt)
		if encodeErr == nil {
			return ref, content, nil
		}
	}

	markRepositoryIncomplete(&item, "repository result exceeded publication limits or could not be validated")

	return operation.EncodeScanRepository(incompleteRepository(item), item.CollectedAt)
}

func (j ObserveJob) writeResult(result operation.ScanResult, outcome operation.Outcome, reason string, now time.Time) error {
	opID := "op-" + result.ID
	envelope := operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: scanEventID(opID, j.Run), OperationID: opID,
		Kind: operation.KindScan, Run: &j.Run, RequestID: j.RequestID, Status: outcome.Status(), Outcome: outcome,
		Reason: redactedDiagnostic(reason), OccurredAt: now.UTC().Truncate(time.Second),
		OperatorRetryAllowed: outcome.Retryable(), ScanResult: &result,
	}

	data, err := operation.Encode(envelope)
	if err != nil {
		return err
	}

	if err := workerprocess.WriteFile(filepath.Join(j.OutputDir, "envelope.json"), data); err != nil {
		return err
	}

	return workerprocess.AppendGitHubOutputs(j.GitHubOutput, map[string]string{
		"event-id": envelope.EventID, "operation-id": opID,
		"payload-digest": fmt.Sprintf("sha256:%x", sha256.Sum256(data)),
	})
}

type scanReadBudget struct {
	Gateway
	remaining, repositoryRemaining int
	exhausted                      bool
}

func (s *scanReadBudget) take() bool {
	if s.remaining == 0 || s.repositoryRemaining == 0 {
		s.exhausted = true

		return false
	}

	s.remaining--
	s.repositoryRemaining--

	return true
}

func (s *scanReadBudget) Get(ctx context.Context, path string, target any) error {
	if !s.take() {
		return errReadBudget
	}

	return s.Gateway.Get(ctx, path, target)
}

func (s *scanReadBudget) JobLog(ctx context.Context, repository, id string) (string, error) {
	if !s.take() {
		return "", errReadBudget
	}

	return s.Gateway.JobLog(ctx, repository, id)
}

func scanEventID(operationID string, run operation.Run) string {
	hash := sha256.Sum256([]byte(strings.Join([]string{
		operationID, run.Repository, run.Workflow, strconv.FormatInt(run.ID, 10), strconv.Itoa(run.Attempt),
	}, "\x00")))

	return fmt.Sprintf("evt-%x", hash[:16])
}
