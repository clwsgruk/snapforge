package maintenance

import (
	"context"
	"time"

	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

func (s *Service) scheduledDiscovery(ctx dbos.Context, input dbos.ScheduledWorkflowInput) (discoveryResult, error) {
	if s.artifacts != nil {
		_, runAsStepErr := dbos.RunAsStep(ctx, func(stepContext context.Context) (int, error) {
			return s.artifacts.Collect(stepContext)
		}, dbos.WithStepName("collect-expired-artifacts"))
		if runAsStepErr != nil {
			return discoveryResult{}, runAsStepErr
		}
	}

	return s.discoverAndEnqueue(ctx, input.ScheduledTime)
}

func (s *Service) discoveryWorkflow(ctx dbos.Context, scheduledAt time.Time) (discoveryResult, error) {
	return s.discoverAndEnqueue(ctx, scheduledAt)
}

func (s *Service) discoverAndEnqueue(ctx dbos.Context, scheduledAt time.Time) (discoveryResult, error) {
	repositories, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (repositories []string, err error) {
		started := time.Now()

		if s.activity != nil {
			s.activity.MaintenanceStarted("discovery")
			defer func() { s.activity.MaintenanceFinished("discovery", started, err) }()
		}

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

		enqueueClassifierHistoryErr := s.enqueueClassifierHistory(ctx, repository, stamp, scheduledAt)
		if enqueueClassifierHistoryErr != nil {
			return result, enqueueClassifierHistoryErr
		}

		result.Enqueued++
	}

	return result, nil
}
