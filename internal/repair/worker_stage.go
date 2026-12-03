package repair

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"

	"github.com/clwsgruk/snapforge/internal/operation"
)

var (
	errStagingPublication = errors.New("staging requires the exact published validated repair and unexpired candidate")
	errStageOptions       = errors.New("durable staging requires an operation, accepted validation, private workspace, result directory and controller run")
)

type stageOptions struct {
	attempt   int
	archive   string
	root      string
	canWrite  bool
	now       time.Time
	authorize func(context.Context, time.Time) error
}

func stagePublishedRepair(ctx context.Context, stager Stager, record databranch.OperationRecord, audit databranch.AuditRecord, validation operation.Envelope, options stageOptions) (operation.Envelope, error) {
	if !validation.EligibleForStaging() || validation.Run.Attempt > options.attempt || audit.EventID != validation.EventID ||
		audit.Entry.OperationID != validation.OperationID || audit.Entry.Outcome != operation.OutcomeValidated ||
		audit.Entry.Run == nil || *audit.Entry.Run != *validation.Run || !audit.Accepted {
		return operation.Envelope{}, errStagingPublication
	}

	validation.Actor = audit.Entry.Actor

	digest, err := databranch.EventDigest(validation)
	if err != nil || digest != audit.PayloadDigest || !slices.ContainsFunc(record.Events, func(event databranch.EventReference) bool {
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

	bound, ok := databranch.RepairStagingEvidence(record, stage)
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
		if result != nil && isInlineRepair(run.Workflow) {
			result.CompareURL = "https://github.com/" + result.StagingRepository + "/compare/" + result.BaseSHA + "..." + result.StagingCommitSHA
		}
	}

	stage.EventID = repairEventID(stage, stage.Staging.CandidateDigest)

	return stage, stage.Validate()
}
