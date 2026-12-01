package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/dashboard/branch"
	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/ledger"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"github.com/spf13/cobra"
)

var (
	errStagingPublication = errors.New("staging requires the exact published validated repair and unexpired candidate")
	errStageOptions       = errors.New("staging requires validation, candidate, private workspace, output and controller run")
)

func newStageRepairCommand() *cobra.Command {
	return newCandidateStagingCommand("stage-repair", "repository", false)
}

func newRepairStageCommand() *cobra.Command {
	return newCandidateStagingCommand("stage", "run-repository", true)
}

func newCandidateStagingCommand(name, repositoryFlag string, useActionsContext bool) *cobra.Command {
	var (
		validationFile, validationID, archive, root, output string
		run                                                 = operation.Run{Workflow: "repair.yml"}
	)

	command := &cobra.Command{
		Use: name, Short: "Stage an exactly bound, published repair candidate", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			stagingRun := run

			if useActionsContext {
				var err error

				stagingRun, err = resolveActionsRun(run, actionsRunOverrides{
					Repository: cmd.Flags().Changed(repositoryFlag),
					ID:         cmd.Flags().Changed("run-id"),
					Attempt:    cmd.Flags().Changed("run-attempt"),
				})
				if err != nil {
					return err
				}
			}

			if validationFile == "" || validationID == "" || archive == "" || root == "" || output == "" ||
				!operation.ValidRepository(stagingRun.Repository) || stagingRun.ID <= 0 || stagingRun.Attempt <= 0 {
				return errStageOptions
			}

			raw, err := readWorkerFile(validationFile, operation.MaxEnvelopeBytes)
			if err != nil {
				return fmt.Errorf("read validation envelope: %w", err)
			}

			validation, err := operation.Decode(raw)
			if err != nil {
				return err
			}

			if validation.EventID != validationID || !validation.EligibleForStaging() ||
				validation.Run.Repository != stagingRun.Repository || validation.Run.Workflow != stagingRun.Workflow ||
				validation.Run.ID != stagingRun.ID || validation.Run.Attempt > stagingRun.Attempt {
				return errStagingPublication
			}

			stage, err := stageRepairEnvelope(cmd.Context(), validation, stagingRun.Attempt, archive, root)
			if err != nil {
				return err
			}

			if stage.EventID == "" {
				return nil
			}

			data, err := encodeRepairEnvelope(stage)
			if err != nil {
				return err
			}

			return writeWorkerFile(output, data)
		},
	}
	flags := command.Flags()
	flags.StringVar(&validationFile, "validation-envelope", "", "Validated worker envelope from this Actions run")
	flags.StringVar(&validationID, "validation-event-id", "", "Published validation event identifier")
	flags.StringVar(&archive, "candidate", "", "Verified repair ZIP from this Actions run")
	flags.StringVar(&root, "workspace-root", "", "Private staging work directory")
	flags.StringVar(&output, "output", "", "Staging envelope output")
	flags.StringVar(&run.Repository, repositoryFlag, "", "Controller repository")
	flags.Int64Var(&run.ID, "run-id", 0, "Executing workflow run ID")
	flags.IntVar(&run.Attempt, "run-attempt", 0, "Executing workflow run attempt")

	return command
}

func stageRepairEnvelope(ctx context.Context, validation operation.Envelope, attempt int, archive, root string) (operation.Envelope, error) {
	client, err := github.NewWithToken(github.Options{AuthToken: os.Getenv("GITHUB_TOKEN")})
	if err != nil {
		return operation.Envelope{}, fmt.Errorf("initialize staging read client: %w", err)
	}

	repository := validation.Run.Repository
	source := branch.NewSource(branch.ClientProviderFunc(func(context.Context) (branch.Client, error) {
		return client, nil
	}), branch.SourceOptions{Repository: repository, StateRef: "refs/heads/data", SnapshotPath: "dashboard.json"})

	view, err := source.Current(ctx)
	if err != nil {
		return operation.Envelope{}, fmt.Errorf("read trusted staging snapshot: %w", err)
	}

	if !view.Trusted || view.Stale {
		return operation.Envelope{}, errStagingPublication
	}

	durable, err := client.RawContents(ctx, repository, "operations/"+validation.OperationID+".json", view.DataSHA)
	if err != nil {
		return operation.Envelope{}, fmt.Errorf("read durable repair operation: %w", err)
	}

	record, err := ledger.DecodeOperationRecord(durable)
	if err != nil {
		return operation.Envelope{}, err
	}

	data, err := client.RawContents(ctx, repository, "audit/index/"+validation.EventID+".json", view.DataSHA)
	if err != nil {
		return operation.Envelope{}, fmt.Errorf("read durable validation audit: %w", err)
	}

	audit, err := ledger.DecodeAuditRecord(data)
	if err != nil {
		return operation.Envelope{}, err
	}

	stager := remediation.GitHubStager{Owner: "clwsgruk", WorkspaceRoot: root}

	options := stageOptions{
		attempt: attempt, archive: archive, root: root, canWrite: os.Getenv("GH_TOKEN") != "", now: time.Now().UTC(),
		authorize: func(ctx context.Context, expiresAt time.Time) error {
			if !time.Now().Before(expiresAt) {
				return remediation.ErrStagingObsolete
			}

			latest, err := source.Current(ctx)
			if err != nil {
				return fmt.Errorf("re-read staging authorization: %w", err)
			}

			if !latest.Trusted || latest.Stale ||
				!snapshot.CanRepair(latest.Findings, latest.ClassificationHistory, validation.Subject.Repository, validation.Subject.FindingID) ||
				!time.Now().Before(expiresAt) {
				return remediation.ErrStagingObsolete
			}

			return nil
		},
	}

	return stagePublishedRepair(ctx, stager, record, audit, validation, options)
}

type stageOptions struct {
	attempt   int
	archive   string
	root      string
	canWrite  bool
	now       time.Time
	authorize func(context.Context, time.Time) error
}

func stagePublishedRepair(ctx context.Context, stager remediation.RepairStager, record ledger.OperationRecord, audit ledger.AuditRecord, validation operation.Envelope, options stageOptions) (operation.Envelope, error) {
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
		if evidence.Kind == "repair-candidate" {
			if stage.Staging.CandidateDigest != "" {
				return operation.Envelope{}, errStagingPublication
			}

			stage.Staging.CandidateDigest = evidence.Digest
		}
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
		result, outcome, reason, err := remediation.StageRepair(ctx, stager, validation, options.archive, options.root, options.canWrite, authorize)
		if err != nil {
			return operation.Envelope{}, err
		}

		stage.Outcome, stage.Status, stage.Reason = outcome, outcome.Status(), reason
		stage.Staging.Proposal = result
	}

	stage.EventID = repairEventID(stage, stage.Staging.CandidateDigest)

	return stage, stage.Validate()
}
