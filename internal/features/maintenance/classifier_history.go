package maintenance

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/clwsgruk/snapforge/internal/classifierstats"
	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

var (
	errInvalidHistoryRepository    = errors.New("invalid history repository")
	errInvalidHistoricalRun        = errors.New("historical run has invalid coordinates or exceeds 100 attempts")
	errHistoricalAttemptMismatch   = errors.New("historical attempt response does not match the requested coordinates")
	errHistoricalAttemptIncomplete = errors.New("historical attempt is not completed")
	errHistorySearchLimit          = errors.New("historical enumeration reached GitHub’s 1,000-result search limit; narrow the configured history window")
	errIncompleteHistoricalJobs    = errors.New("historical job enumeration is incomplete")
	errIncompleteHistoricalInput   = errors.New("historical job input is incomplete")
)

type historyInput struct {
	Repository string
	Until      time.Time
}

func (s *Service) enqueueClassifierHistory(ctx dbos.Context, repository, stamp string, until time.Time) error {
	if s.currentConfig().AnalyticsHistoryDays <= 0 {
		return nil
	}

	attributes, err := execution.Attributes(repository, "classifier-history", "")
	if err != nil {
		return err
	}

	_, err = dbos.RunWorkflow(ctx, s.classifierHistoryWorkflow,
		historyInput{Repository: repository, Until: until},
		dbos.WithWorkflowID("classifier-history:"+safe(repository)+":"+stamp),
		dbos.WithWorkflowAttributes(attributes),
		dbos.WithQueue(s.historyQ),
		dbos.WithQueuePartitionKey(repository),
	)

	return err
}

func (s *Service) classifierHistoryWorkflow(ctx dbos.Context, input historyInput) (bool, error) {
	return dbos.RunAsStep(ctx, func(stepContext context.Context) (bool, error) {
		return true, s.collectClassifierHistory(stepContext, input)
	}, dbos.WithStepName("collect-classifier-history"), dbos.WithStepMaxRetries(2), dbos.WithStepBaseInterval(time.Minute))
}

// collectClassifierHistory walks a bounded creation window, including earlier
// failed attempts of currently successful runs. The independent queue and a
// deterministic-only triage service cannot enqueue recovery or invoke agents.
func (s *Service) collectClassifierHistory(ctx context.Context, input historyInput) error {
	if normalizeRepository(input.Repository) != input.Repository {
		return errInvalidHistoryRepository
	}

	days := s.currentConfig().AnalyticsHistoryDays
	if days <= 0 {
		return nil
	}

	until := input.Until.UTC()
	if until.IsZero() {
		until = time.Now().UTC()
	}

	since := until.AddDate(0, 0, -days)
	coverage := classifierstats.Coverage{Key: "history:" + input.Repository, Repository: input.Repository, Since: since.Format(time.RFC3339), Status: "catching-up"}

	checkpoints, err := s.store.ClassifierCoverage(ctx)
	if err != nil {
		return err
	}

	for _, c := range checkpoints {
		if c.Key == coverage.Key {
			coverage = c
		}
	}
	// Revisit the entire bounded window: a run created before a prior watermark
	// can finish later or acquire a new attempt. Deduplication makes this safe.
	coverage.Status = "catching-up"
	coverage.Error = ""

	saveClassifierCoverageErr := s.store.SaveClassifierCoverage(ctx, coverage)
	if saveClassifierCoverageErr != nil {
		return saveClassifierCoverageErr
	}

	err = s.collectHistoryWindow(ctx, input.Repository, since, until)
	if err != nil {
		coverage.Status = "partial"
		coverage.Error = classifierstats.Redact(err.Error())
	} else {
		coverage.Status = "current"
		coverage.Through = until.Format(time.RFC3339)
	}

	return errors.Join(err, s.store.SaveClassifierCoverage(ctx, coverage))
}

func (s *Service) collectHistoryWindow(ctx context.Context, repository string, since, until time.Time) error {
	for page := 1; page <= 10; page++ {
		response := struct {
			Runs []map[string]any `json:"workflow_runs"`
		}{}
		createdRange := since.Format(time.RFC3339) + ".." + until.Format(time.RFC3339)
		path := fmt.Sprintf("repos/%s/actions/runs?status=completed&per_page=100&page=%d&created=%s",
			repository, page, url.QueryEscape(createdRange))

		getErr := s.gateway.Get(ctx, path, &response)
		if getErr != nil {
			return fmt.Errorf("enumerate historical runs: %w", getErr)
		}

		for _, run := range response.Runs {
			runID := integer64(run["id"])

			attempts := integer(run["run_attempt"])
			if runID <= 0 || attempts < 1 || attempts > 100 {
				return errInvalidHistoricalRun
			}

			for attempt := 1; attempt <= attempts; attempt++ {
				prior, err := s.store.HasClassifierAttempt(ctx, repository, runID, attempt, triage.PolicyRevision)
				if err != nil {
					return err
				}

				if prior {
					continue
				}

				exact := run
				if attempt != attempts {
					exact = map[string]any{}

					getErr2 := s.gateway.Get(ctx, fmt.Sprintf("repos/%s/actions/runs/%d/attempts/%d", repository, runID, attempt), &exact)
					if getErr2 != nil {
						return getErr2
					}
				}

				if integer64(exact["id"]) != runID || integer(exact["run_attempt"]) != attempt {
					return errHistoricalAttemptMismatch
				}

				if text(exact["status"]) != "completed" {
					return errHistoricalAttemptIncomplete
				}

				if text(exact["conclusion"]) == "success" || text(exact["conclusion"]) == "skipped" {
					continue
				}

				exact["repo"] = repository
				exact["id"] = runID
				exact["run_attempt"] = attempt

				classifyHistoricalAttemptErr := s.classifyHistoricalAttempt(ctx, exact)
				if classifyHistoricalAttemptErr != nil {
					return classifyHistoricalAttemptErr
				}
			}
		}

		if len(response.Runs) < 100 {
			return nil
		}
	}

	return errHistorySearchLimit
}

func (s *Service) classifyHistoricalAttempt(ctx context.Context, run map[string]any) error {
	details, collectionErr := s.collector.CollectAttemptEvidence(ctx, run, s.currentConfig().Collection)

	acquired, err := snapshot.DecodeJobEvidence(details["job_evidence"])
	if err != nil {
		// Historical acquisition previously returned the underlying JSON error.
		// The decoder guarantees one operation wrapper; keep that boundary intact.
		return errors.Unwrap(err)
	}

	jobs := triageJobEvidence(acquired)

	complete, _ := details["evidence_complete"].(bool)
	input := triage.Input{Finding: harness.Finding{Repository: text(run["repo"])}, BaseSHA: text(run["head_sha"]), WorkflowPath: text(run["path"])}

	signal, results, err := triage.New(triage.Registry(), nil).ClassifyJobs(ctx, input, jobs, complete)
	if len(results) == 0 {
		results = []triage.JobResult{{Job: triage.JobEvidence{}}}
	}

	a := classificationAssessment{
		ApplicationRevision: applicationRevision(),
		PolicyRevision:      triage.PolicyRevision,
		Classification:      harness.Classification{CreatedAt: time.Now().UTC()},
		Signal:              signal,
		Jobs:                results,
		WorkflowPath:        input.WorkflowPath,
		Source: assessmentSource{
			Repository:  input.Finding.Repository,
			RunID:       integer64(run["id"]),
			RunAttempt:  integer(run["run_attempt"]),
			HeadSHA:     input.BaseSHA,
			CompletedAt: text(run["updated_at"]),
			Complete:    complete,
		},
	}
	if !complete && collectionErr == nil {
		collectionErr = errIncompleteHistoricalJobs
	}

	for _, job := range jobs {
		if !job.Complete && collectionErr == nil {
			collectionErr = errIncompleteHistoricalInput
		}
	}

	joinFailure := errors.Join(collectionErr, err)
	if joinFailure != nil {
		a.Error = joinFailure.Error()
	}
	// Partial acquisition is retryable and must not permanently claim a complete
	// historical census. Keep the partial evaluation but do not advance coverage.
	recordAssessmentErr := s.recordAssessment(ctx, a, "", "historical-replay")
	if recordAssessmentErr != nil {
		return recordAssessmentErr
	}

	joinErr := errors.Join(collectionErr, err)
	if joinErr != nil {
		return joinErr
	}

	return s.store.CompleteClassifierAttempt(ctx, input.Finding.Repository,
		integer64(run["id"]), integer(run["run_attempt"]), triage.PolicyRevision)
}
