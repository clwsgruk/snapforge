package repair

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/ledger"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

var (
	errStagingPublication = errors.New("staging requires the exact published validated repair and unexpired candidate")
	errStageOptions       = errors.New("staging requires validation, candidate, private workspace, output and controller run")
)

// StagingOptions identifies the published validation and its private staging inputs.
type StagingOptions struct {
	Run                                                              operation.Run
	ValidationFile, ValidationID, Archive, WorkspaceRoot, OutputPath string
	ReadToken, GitHubOutput                                          string
	CanWrite                                                         bool
}

// StageWorker verifies the validation publication and writes any staging outcome.
func StageWorker(ctx context.Context, options StagingOptions) error {
	if options.ValidationFile == "" || options.ValidationID == "" || options.Archive == "" ||
		options.WorkspaceRoot == "" || options.OutputPath == "" || !operation.ValidRepository(options.Run.Repository) ||
		options.Run.ID <= 0 || options.Run.Attempt <= 0 {
		return errStageOptions
	}

	data, err := workerprocess.ReadFile(options.ValidationFile, operation.MaxEnvelopeBytes)
	if err != nil {
		return fmt.Errorf("read validation envelope: %w", err)
	}

	validation, err := operation.Decode(data)
	if err != nil {
		return err
	}

	if validation.EventID != options.ValidationID || !validation.EligibleForStaging() ||
		validation.Run.Repository != options.Run.Repository || validation.Run.Workflow != options.Run.Workflow ||
		validation.Run.ID != options.Run.ID || validation.Run.Attempt > options.Run.Attempt {
		return errStagingPublication
	}

	staged, err := stageRepairEnvelope(ctx, validation, options)
	if err != nil {
		return err
	}

	if staged.EventID == "" {
		return nil
	}

	return writeWorkerEnvelopeOutputs(options.OutputPath, options.GitHubOutput, staged, repairEnvelopeOutputs)
}

func stageRepairEnvelope(ctx context.Context, validation operation.Envelope, options StagingOptions) (operation.Envelope, error) {
	client, err := github.NewWithToken(github.Options{AuthToken: options.ReadToken})
	if err != nil {
		return operation.Envelope{}, fmt.Errorf("initialize staging read client: %w", err)
	}

	repository := validation.Run.Repository
	reader := databranch.Reader{Repository: repository}

	revision, err := reader.Current(ctx, client)
	if err != nil {
		return operation.Envelope{}, fmt.Errorf("read trusted staging snapshot: %w", err)
	}

	if !revision.Trusted {
		return operation.Envelope{}, errStagingPublication
	}

	durable, err := client.RawContents(ctx, repository, "operations/"+validation.OperationID+".json", revision.SHA)
	if err != nil {
		return operation.Envelope{}, fmt.Errorf("read durable repair operation: %w", err)
	}

	record, err := ledger.DecodeOperationRecord(durable)
	if err != nil {
		return operation.Envelope{}, err
	}

	data, err := client.RawContents(ctx, repository, "audit/index/"+validation.EventID+".json", revision.SHA)
	if err != nil {
		return operation.Envelope{}, fmt.Errorf("read durable validation audit: %w", err)
	}

	audit, err := ledger.DecodeAuditRecord(data)
	if err != nil {
		return operation.Envelope{}, err
	}

	stager := GitHubStager{Owner: "clwsgruk", WorkspaceRoot: options.WorkspaceRoot}

	bound := stageOptions{
		attempt: options.Run.Attempt, archive: options.Archive, root: options.WorkspaceRoot, canWrite: options.CanWrite, now: time.Now().UTC(),
		authorize: func(ctx context.Context, expiresAt time.Time) error {
			if !time.Now().Before(expiresAt) {
				return ErrStagingObsolete
			}

			latest, err := reader.Current(ctx, client)
			if err != nil {
				return fmt.Errorf("re-read staging authorization: %w", err)
			}

			if !latest.Trusted ||
				!snapshot.CanRepair(latest.Dashboard.Findings, latest.Dashboard.Classifications, validation.Subject.Repository, validation.Subject.FindingID) ||
				!time.Now().Before(expiresAt) {
				return ErrStagingObsolete
			}

			return nil
		},
	}

	return stagePublishedRepair(ctx, stager, record, audit, validation, bound)
}

type stageOptions struct {
	attempt   int
	archive   string
	root      string
	canWrite  bool
	now       time.Time
	authorize func(context.Context, time.Time) error
}

func stagePublishedRepair(ctx context.Context, stager Stager, record ledger.OperationRecord, audit ledger.AuditRecord, validation operation.Envelope, options stageOptions) (operation.Envelope, error) {
	if !validation.EligibleForStaging() || validation.Run.Attempt > options.attempt || audit.EventID != validation.EventID ||
		audit.Entry.OperationID != validation.OperationID || audit.Entry.Outcome != operation.OutcomeValidated ||
		audit.Entry.Run == nil || *audit.Entry.Run != *validation.Run || !audit.Accepted {
		return operation.Envelope{}, errStagingPublication
	}

	validation.Actor = audit.Entry.Actor

	digest, err := ledger.EventDigest(validation)
	if err != nil || digest != audit.PayloadDigest || !slices.ContainsFunc(record.Events, func(event ledger.EventReference) bool {
		return event.EventID == validation.EventID && event.PayloadDigest == digest && event.Outcome == operation.OutcomeValidated
	}) {
		return operation.Envelope{}, errStagingPublication
	}

	run := *validation.Run
	run.Attempt, run.JobID = options.attempt, 0
	stage := operation.Envelope{
		SchemaVersion: operation.SchemaVersion, OperationID: validation.OperationID, Kind: operation.KindRepair,
		Run: &run, RepairIteration: validation.RepairIteration, OccurredAt: options.now,
		Subject: validation.Subject, Lineage: validation.Lineage, RequestID: validation.RequestID,
		Staging: &operation.RepairStaging{ValidationEventID: validation.EventID, ValidationAttempt: validation.Run.Attempt},
	}

	for _, evidence := range validation.Evidence {
		if evidence.Kind != "repair-candidate" {
			continue
		}

		if stage.Staging.CandidateDigest != "" {
			return operation.Envelope{}, errStagingPublication
		}

		stage.Staging.CandidateDigest = evidence.Digest
	}

	bound, ok := ledger.RepairStagingEvidence(record, stage)
	if !ok || !options.now.Before(bound.ExpiresAt) {
		return operation.Envelope{}, errStagingPublication
	}

	if record.StagingOutcome == operation.OutcomeStaged {
		return operation.Envelope{}, nil
	}

	authorize := func(ctx context.Context) error {
		if options.authorize != nil {
			return options.authorize(ctx, bound.ExpiresAt)
		}

		return nil
	}

	if err := authorize(ctx); err != nil {
		stage.Outcome, stage.Status = operation.OutcomeWorkerError, operation.StatusFailed
		stage.Reason = "The finding or its validation evidence is no longer eligible for staging"
	} else {
		result, outcome, reason, err := StageRepair(ctx, stager, validation, options.archive, options.root, options.canWrite, authorize)
		if err != nil {
			return operation.Envelope{}, err
		}

		stage.Outcome, stage.Status, stage.Reason = outcome, outcome.Status(), reason
		stage.Staging.Proposal = result
	}

	stage.EventID = repairEventID(stage, stage.Staging.CandidateDigest)

	return stage, stage.Validate()
}
