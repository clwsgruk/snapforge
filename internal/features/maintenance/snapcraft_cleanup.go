package maintenance

import (
	"context"
	"errors"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

var errMissingContainerCleaner = errors.New("snapcraft container cleaner is unavailable")

func (s *Service) scheduledSnapcraftCleanup(ctx dbos.Context, _ dbos.ScheduledWorkflowInput) (CleanupResult, error) {
	return dbos.RunAsStep(ctx, func(stepContext context.Context) (CleanupResult, error) {
		if s.cleaner == nil {
			return CleanupResult{}, errMissingContainerCleaner
		}

		cleanupContext, cancel := context.WithTimeout(stepContext, 15*time.Minute)
		defer cancel()

		return s.cleaner.CleanupSnapcraftContainers(cleanupContext, time.Now().Add(-3*time.Hour))
	}, dbos.WithStepName("remove-stale-snapcraft-containers"))
}
