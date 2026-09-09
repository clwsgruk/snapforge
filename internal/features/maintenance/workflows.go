package maintenance

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/notification"
	"github.com/clwsgruk/snapforge/internal/features/recovery"
	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/state"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

// RepositoryInput identifies one independently durable repository scan.
type RepositoryInput struct {
	Repository string `json:"repository"`
}

type discoveryResult struct {
	Repositories int `json:"repositories"`
	Enqueued     int `json:"enqueued"`
}

type repositoryResult struct {
	ObservationRef string `json:"observation_ref"`
	Findings       int    `json:"findings"`
}

type publicationResult struct {
	Findings           []findingInput `json:"findings"`
	InvalidatedReviews int            `json:"invalidated_reviews"`
}

type findingResult struct {
	FindingID   string `json:"finding_id"`
	Disposition string `json:"disposition,omitempty"`
	Outcome     string `json:"outcome"`
}

const triagePolicyRevision = "triage-v9"

func (s *Service) scheduledDiscovery(ctx dbos.Context, input dbos.ScheduledWorkflowInput) (discoveryResult, error) {
	if s.artifacts != nil {
		if _, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (int, error) {
			return s.artifacts.Collect(stepContext)
		}, dbos.WithStepName("collect-expired-artifacts")); err != nil {
			return discoveryResult{}, err
		}
	}
	return s.discoverAndEnqueue(ctx, input.ScheduledTime)
}

func (s *Service) discoveryWorkflow(ctx dbos.Context, scheduledAt time.Time) (discoveryResult, error) {
	return s.discoverAndEnqueue(ctx, scheduledAt)
}

func (s *Service) discoverAndEnqueue(ctx dbos.Context, scheduledAt time.Time) (discoveryResult, error) {
	repositories, err := dbos.RunAsStep(ctx, func(stepContext context.Context) ([]string, error) {
		return s.collector.DiscoverRepositories(stepContext, s.currentConfig().Collection)
	}, dbos.WithStepName("discover-tokenator-repositories"), dbos.WithStepMaxRetries(3), dbos.WithStepBaseInterval(time.Second))
	if err != nil {
		return discoveryResult{}, err
	}
	result := discoveryResult{Repositories: len(repositories)}
	stamp := scheduledAt.UTC().Format("20060102T150405Z")
	if scheduledAt.IsZero() {
		stamp = time.Now().UTC().Format("20060102T150405Z")
	}
	for _, name := range repositories {
		repository := normalizeRepository(name)
		attributes, err := execution.Attributes(repository, "repository-scan", "")
		if err != nil {
			return result, err
		}
		_, err = dbos.RunWorkflow(ctx, s.repositoryWorkflow, RepositoryInput{Repository: repository},
			dbos.WithWorkflowID("repository-scan:"+safe(repository)+":"+stamp), dbos.WithWorkflowAttributes(attributes),
			dbos.WithQueue(s.repositoryQ), dbos.WithQueuePartitionKey(repository))
		if err != nil {
			return result, err
		}
		result.Enqueued++
	}
	return result, nil
}

func (s *Service) repositoryWorkflow(ctx dbos.Context, input RepositoryInput) (repositoryResult, error) {
	if normalizeRepository(input.Repository) != input.Repository {
		return repositoryResult{}, errors.New("repository workflow input is invalid")
	}
	reference, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (string, error) {
		return s.collector.CollectRepository(stepContext, s.currentConfig().Collection, input.Repository)
	}, dbos.WithStepName("collect-repository"), dbos.WithStepMaxRetries(3), dbos.WithStepBaseInterval(5*time.Second))
	if err != nil {
		return repositoryResult{}, err
	}
	publication, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (publicationResult, error) {
		observation := map[string]any{}
		if err := s.store.ReadDocument(stepContext, reference, &observation); err != nil {
			return publicationResult{}, err
		}
		items := extractFindings(input.Repository, reference, observation)
		now := time.Now().UTC()
		seen := make([]string, 0, len(items))
		for index := range items {
			items[index].Finding.FirstSeenAt, items[index].Finding.LastSeenAt = now, now
			if err := s.store.UpsertFinding(stepContext, items[index].Finding); err != nil {
				return publicationResult{}, err
			}
			seen = append(seen, items[index].Finding.ID)
		}
		invalidated := 0
		if len(anyList(observation["collector_errors"])) == 0 {
			var err error
			invalidated, err = s.store.ResolveMissingFindings(stepContext, input.Repository, seen, now)
			if err != nil {
				return publicationResult{}, err
			}
		}
		return publicationResult{Findings: items, InvalidatedReviews: invalidated}, nil
	}, dbos.WithStepName("publish-repository-findings"), dbos.WithStepMaxRetries(3))
	if err != nil {
		return repositoryResult{}, err
	}
	if publication.InvalidatedReviews > 0 {
		if _, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (bool, error) {
			return true, s.DeliverDecisions(stepContext)
		}, dbos.WithStepName("deliver-invalidated-decisions")); err != nil {
			return repositoryResult{}, err
		}
	}
	for _, finding := range publication.Findings {
		workflowID := ""
		if finding.NotificationKind != "" {
			workflowID = notificationFindingExecutionID(
				finding.Finding.ID, s.currentConfig().WritesEnabled, finding.Finding.LastSeenAt,
			)
		} else {
			suffix := fmt.Sprint(finding.RunAttempt)
			if s.currentConfig().WritesEnabled {
				suffix += ":writes"
			} else {
				suffix += ":observe"
			}
			suffix += ":" + triagePolicyRevision
			workflowID = "finding:" + safe(finding.Finding.ID) + ":" + suffix
		}
		attributes, err := execution.Attributes(input.Repository, "finding", finding.Finding.ID)
		if err != nil {
			return repositoryResult{}, err
		}
		_, err = dbos.RunWorkflow(ctx, s.findingWorkflow, finding,
			dbos.WithWorkflowID(workflowID), dbos.WithWorkflowAttributes(attributes))
		if err != nil {
			return repositoryResult{}, err
		}
	}
	return repositoryResult{ObservationRef: reference, Findings: len(publication.Findings)}, nil
}

func (s *Service) findingWorkflow(ctx dbos.Context, input findingInput) (findingResult, error) {
	if input.Finding.Repository == "" {
		return findingResult{}, errors.New("finding workflow requires one repository")
	}
	if input.NotificationKind != "" {
		return s.delegateNotification(ctx, input)
	}
	assessment, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (classificationAssessment, error) {
		return s.classifyFinding(stepContext, input)
	}, dbos.WithStepName("classify-finding"), dbos.WithStepMaxRetries(2))
	if err != nil {
		return findingResult{}, err
	}
	classification := assessment.Classification
	classification, guidance, outcome, err := s.awaitClassificationReview(ctx, input, classification, assessment.Signal.Recovery)
	if err != nil || outcome != "" {
		return findingResult{FindingID: input.Finding.ID, Outcome: outcome}, err
	}
	if classification.Disposition == harness.Transient {
		if !s.currentConfig().WritesEnabled {
			return findingResult{FindingID: input.Finding.ID, Disposition: "transient", Outcome: "recovery-disabled"}, nil
		}
		if assessment.Signal.Recovery == "pages-state" {
			return s.recoverPages(ctx, input, assessment, classification)
		}
		return s.delegateRerun(ctx, input, classification, assessment.Signal.Recovery == triage.RecoveryGitHubTimeout)
	}
	if classification.Disposition == harness.Blocked {
		workflowID, workflowErr := dbos.GetWorkflowID(ctx)
		if workflowErr != nil {
			return findingResult{}, workflowErr
		}
		_, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (harness.ActionItem, error) {
			return s.createBlockedNotification(stepContext, workflowID, input, classification)
		}, dbos.WithStepName("queue-blocked-notification"))
		return findingResult{
			FindingID: input.Finding.ID, Disposition: string(classification.Disposition),
			Outcome: "blocked-notification-queued",
		}, err
	}
	if assessment.Signal.Recovery == "pages-state" {
		return s.pagesReview(ctx, input, classification, "Pages deployment state requires operator investigation and Pages-specific verification. A native snap build cannot justify a repair for this failure.")
	}
	return s.delegateRemediation(ctx, input, classification, guidance, assessment.Signal.Validation)
}

func (s *Service) delegateNotification(ctx dbos.Context, input findingInput) (findingResult, error) {
	attributes, err := execution.Attributes(input.Finding.Repository, "github-fyi", input.Finding.ID)
	if err != nil {
		return findingResult{}, err
	}
	handle, err := dbos.RunWorkflow(ctx, s.notifyWorkflow, input,
		dbos.WithWorkflowID(notificationExecutionID(input.Finding.ID, s.currentConfig().WritesEnabled, input.Finding.LastSeenAt)), dbos.WithWorkflowAttributes(attributes),
		dbos.WithQueue(s.mutationQ), dbos.WithQueuePartitionKey(input.Finding.Repository))
	if err != nil {
		return findingResult{}, err
	}
	if _, err := handle.GetResult(); err != nil {
		return findingResult{}, err
	}
	return findingResult{FindingID: input.Finding.ID, Outcome: "notification-checked"}, nil
}

func notificationExecutionID(findingID string, writesEnabled bool, observedAt time.Time) string {
	return "notify:" + safe(findingID) + ":" + notificationExecutionSuffix(writesEnabled, observedAt)
}

func notificationFindingExecutionID(findingID string, writesEnabled bool, observedAt time.Time) string {
	return "finding:" + safe(findingID) + ":notify:" + notificationExecutionSuffix(writesEnabled, observedAt)
}

func notificationExecutionSuffix(writesEnabled bool, observedAt time.Time) string {
	mode := "observe"
	if writesEnabled {
		mode = "writes"
	}
	return mode + ":" + observedAt.UTC().Format("20060102T150405.000000000Z")
}

func (s *Service) delegateRerun(ctx dbos.Context, input findingInput, classification harness.Classification, allowTimeout bool) (findingResult, error) {
	attributes, err := execution.Attributes(input.Finding.Repository, "automatic-rerun", input.Finding.ID)
	if err != nil {
		return findingResult{}, err
	}
	input.AllowTimeoutRerun = allowTimeout
	handle, err := dbos.RunWorkflow(ctx, s.rerunWorkflow, input,
		dbos.WithWorkflowID(rerunExecutionID(input.Finding.ID, classification.ID)), dbos.WithWorkflowAttributes(attributes),
		dbos.WithQueue(s.mutationQ), dbos.WithQueuePartitionKey(input.Finding.Repository))
	if err != nil {
		return findingResult{}, err
	}
	result, err := handle.GetResult()
	if err != nil {
		return findingResult{}, err
	}
	outcome := "rerun-requested"
	if !result.Requested {
		outcome = "rerun-not-needed"
	}
	return findingResult{FindingID: input.Finding.ID, Disposition: string(classification.Disposition), Outcome: outcome}, nil
}

func rerunExecutionID(findingID, classificationID string) string {
	return "rerun:" + safe(findingID) + ":" + safe(classificationID)
}

func (s *Service) awaitClassificationReview(ctx dbos.Context, input findingInput, classification harness.Classification, recovery string) (harness.Classification, string, string, error) {
	if classification.Authoritative {
		if classification.Disposition != harness.Transient {
			return classification, "", "", nil
		}
		if recovery == triage.RecoveryGitHubTimeout {
			return classification, "", "", nil
		}
		priorRerun, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (bool, error) {
			return s.store.HasPriorSuccess(stepContext, "automatic-rerun:"+input.Finding.ID)
		}, dbos.WithStepName("check-automatic-rerun-budget"))
		if err != nil || !priorRerun {
			return classification, "", "", err
		}
		// Retry exhaustion is a policy decision, not evidence of a repository bug.
		// Preserve the classification and require an operator before another rerun.
		classification.Summary = "This failure is still transient, but its automatic rerun allowance is exhausted. Confirm transient to request another rerun. " + classification.Summary
	}
	workflowID, err := dbos.GetWorkflowID(ctx)
	if err != nil {
		return classification, "", "", err
	}
	item, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (harness.ActionItem, error) {
		return s.createClassificationReview(stepContext, workflowID, input, classification)
	}, dbos.WithStepName("queue-classification-review"))
	if err != nil {
		return classification, "", "", err
	}
	decision, err := dbos.Recv[harness.Decision](ctx, "decision", 365*24*time.Hour)
	if err != nil {
		return classification, "", "", err
	}
	if decision.ActionID != item.ID || decision.State == harness.ActionRejected || decision.State == harness.ActionAcknowledged {
		return classification, "", "dismissed", nil
	}
	if decision.Disposition != harness.Transient && decision.Disposition != harness.NonTransient {
		return classification, "", "", errors.New("classification review did not provide a valid disposition")
	}
	classification.Disposition, classification.Authoritative = decision.Disposition, true
	// Explicit operator judgment supersedes the model's confidence. The original
	// immutable classification remains available in history.
	classification.Confidence = 1
	classification.ClassifierID, classification.ID = "human:"+decision.Actor, classification.ID+":human"
	classification.Revision, classification.CreatedAt = 0, time.Now().UTC()
	_, err = dbos.RunAsStep(ctx, func(stepContext context.Context) (bool, error) {
		return true, s.store.AddClassification(stepContext, classification)
	}, dbos.WithStepName("record-human-classification"))
	return classification, strings.TrimSpace(decision.Guidance), "", err
}

func (s *Service) rerunWorkflow(ctx dbos.Context, input findingInput) (recovery.RerunResult, error) {
	if !s.currentConfig().WritesEnabled {
		return recovery.RerunResult{}, errors.New("GitHub writes are disabled")
	}
	workflowID, err := dbos.GetWorkflowID(ctx)
	if err != nil {
		return recovery.RerunResult{}, err
	}
	if input.RerunOverride && strings.TrimSpace(input.Operator) != "" {
		if _, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (int64, error) {
			return s.store.AppendActionEvent(stepContext, state.ActionEvent{
				EventKey: "requested-rerun:" + workflowID, Action: "requested-rerun", ActorType: state.ActionActorOperator,
				ActorIdentity: input.Operator, ExecutionID: workflowID, Repository: input.Finding.Repository,
				ExternalURL: input.Finding.SourceURL, ExternalLabel: "View GitHub workflow",
			})
		}, dbos.WithStepName("record-requested-rerun-event")); err != nil {
			return recovery.RerunResult{}, err
		}
	}
	result, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (recovery.RerunResult, error) {
		if input.RunID <= 0 || input.RunAttempt <= 0 || input.HeadSHA == "" {
			observation := map[string]any{}
			if err := s.store.ReadDocument(stepContext, input.ObservationRef, &observation); err != nil {
				return recovery.RerunResult{}, fmt.Errorf("read rerun observation: %w", err)
			}
			var err error
			input, err = hydrateRunCoordinates(input, observation)
			if err != nil {
				return recovery.RerunResult{}, err
			}
		}
		rerun := s.rerunner.RerunFailedJobs
		if input.RerunOverride {
			rerun = s.rerunner.RerunWorkflow
		}
		result, err := rerun(stepContext, recovery.RerunInput{
			Repository: input.Finding.Repository, RunID: input.RunID, RunAttempt: input.RunAttempt, HeadSHA: input.HeadSHA,
			AllowTimeout: input.AllowTimeoutRerun,
		})
		status := "succeeded"
		if err != nil {
			status = "failed"
		}
		_, auditErr := s.store.AppendAudit(stepContext, map[string]any{
			"repo": input.Finding.Repository, "action": "automatic-rerun",
			"mode": "write-actions", "status": status, "dedupe_key": "automatic-rerun:" + input.Finding.ID,
			"operator_override": input.RerunOverride,
			"url":               input.Finding.SourceURL, "reason": errorText(err),
		})
		return result, errors.Join(err, auditErr)
	}, dbos.WithStepName(map[bool]string{true: "rerun-github-workflow", false: "rerun-failed-jobs"}[input.RerunOverride]),
		dbos.WithStepMaxRetries(2), dbos.WithStepBaseInterval(15*time.Second))
	if err != nil {
		return recovery.RerunResult{}, err
	}
	if result.Requested || result.CurrentAttempt > result.TriggeringAttempt {
		_, err = dbos.RunAsStep(ctx, func(stepContext context.Context) (int64, error) {
			return s.store.AppendActionEvent(stepContext, state.ActionEvent{
				EventKey: "reran-workflow:" + workflowID, Action: "reran-workflow",
				ActorType: state.ActionActorSnapforge, ActorIdentity: "Snapforge", ExecutionID: workflowID,
				Repository: input.Finding.Repository, ExternalURL: result.RunURL, ExternalLabel: "View GitHub workflow",
			})
		}, dbos.WithStepName("record-reran-workflow-event"))
	}
	return result, err
}

func (s *Service) notifyWorkflow(ctx dbos.Context, input findingInput) (bool, error) {
	config := s.currentConfig()
	if !config.WritesEnabled {
		return false, nil
	}
	notifier, err := notification.New(s.gateway, config.NotificationUser)
	if err != nil {
		return false, err
	}
	workflowID, err := dbos.GetWorkflowID(ctx)
	if err != nil {
		return false, err
	}
	written, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (bool, error) {
		dedupe := "github-fyi:" + input.Finding.ID
		prior, err := s.store.HasPriorSuccess(stepContext, dedupe)
		if err != nil || prior {
			return false, err
		}
		written, err := notifier.Notify(stepContext, notification.Candidate{
			Repository: input.Finding.Repository, Number: input.Number, Kind: input.NotificationKind,
		})
		status := "succeeded"
		if !written && err == nil {
			status = "not-needed"
		} else if err != nil {
			status = "failed"
		}
		_, auditErr := s.store.AppendAudit(stepContext, map[string]any{
			"repo": input.Finding.Repository, "action": "github-fyi",
			"mode": "write-actions", "status": status, "dedupe_key": dedupe, "url": input.Finding.SourceURL, "reason": errorText(err),
		})
		return written, errors.Join(err, auditErr)
	}, dbos.WithStepName("participation-aware-fyi"), dbos.WithStepMaxRetries(2))
	if err != nil || !written {
		return written, err
	}
	_, err = dbos.RunAsStep(ctx, func(stepContext context.Context) (int64, error) {
		return s.store.AppendActionEvent(stepContext, state.ActionEvent{
			EventKey: "commented:" + workflowID, Action: "commented", ActorType: state.ActionActorSnapforge,
			ActorIdentity: "Snapforge", ExecutionID: workflowID, Repository: input.Finding.Repository,
			ExternalURL: input.Finding.SourceURL, ExternalLabel: "View on GitHub",
		})
	}, dbos.WithStepName("record-commented-event"))
	return written, err
}

func classificationRecord(input findingInput, signal triage.Signal) harness.Classification {
	hash := sha256.Sum256([]byte(input.Finding.ID + "\x00" + input.ObservationRef + "\x00" + signal.ClassifierID))
	return harness.Classification{
		ID: "classification-" + hex.EncodeToString(hash[:16]), FindingID: input.Finding.ID,
		Repository: input.Finding.Repository, ClassifierID: signal.ClassifierID, Disposition: signal.Disposition,
		Confidence: signal.Confidence, Summary: signal.Summary, Evidence: signal.Evidence, Authoritative: signal.Authoritative,
		CreatedAt: time.Now().UTC(),
	}
}

func (s *Service) createClassificationReview(ctx context.Context, workflowID string, input findingInput, classification harness.Classification) (harness.ActionItem, error) {
	binding, nonce, err := actionIdentity(classification)
	if err != nil {
		return harness.ActionItem{}, err
	}
	item := harness.ActionItem{
		ID: "review:" + classification.ID, Kind: "classification-review", Repository: input.Finding.Repository,
		FindingID: input.Finding.ID, ExecutionID: workflowID, Title: "Classify " + input.Finding.Summary,
		Summary: classification.Summary, State: harness.ActionPending, BindingHash: binding,
		Nonce: nonce, CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(30 * 24 * time.Hour),
	}
	if err := s.store.CreateActionItem(ctx, item); err != nil {
		return harness.ActionItem{}, err
	}
	return item, s.DeliverDecisions(ctx)
}

func (s *Service) createBlockedNotification(ctx context.Context, workflowID string, input findingInput, classification harness.Classification) (harness.ActionItem, error) {
	binding, nonce, err := actionIdentity(classification)
	if err != nil {
		return harness.ActionItem{}, err
	}
	item := harness.ActionItem{
		ID: "blocked:" + classification.ID, Kind: "blocked-failure", Repository: input.Finding.Repository,
		FindingID: input.Finding.ID, ExecutionID: workflowID, Title: "Action required: " + input.Finding.Summary, Summary: classification.Summary,
		State: harness.ActionPending, BindingHash: binding, Nonce: nonce, CreatedAt: time.Now().UTC(),
	}
	return item, s.store.CreateActionItem(ctx, item)
}

func actionIdentity(value any) (string, string, error) {
	bindingData, err := json.Marshal(value)
	if err != nil {
		return "", "", err
	}
	binding := sha256.Sum256(bindingData)
	nonceBytes := make([]byte, 24)
	if _, err := rand.Read(nonceBytes); err != nil {
		return "", "", err
	}
	return hex.EncodeToString(binding[:]), hex.EncodeToString(nonceBytes), nil
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
