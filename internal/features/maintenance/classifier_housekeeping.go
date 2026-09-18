package maintenance

import (
	"context"
	"time"
)

// ConfigureAnalytics sets process-level read-only ingestion and retention limits.
// Configuration changes for action policy preserve these independent settings.
func (s *Service) ConfigureAnalytics(historyDays, retentionDays int) {
	current := s.currentConfig()
	current.AnalyticsHistoryDays = historyDays
	current.AnalyticsRetentionDays = retentionDays
	s.config.Store(&current)
}

// MaintainClassifierHistory resumes the local projection outbox and expires old
// expanded evidence. It makes no GitHub requests and stops when ctx is cancelled.
func (s *Service) MaintainClassifierHistory(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}

		done, err := s.MigrateClassifierHistory(ctx)
		interval := time.Second

		if err != nil {
			s.logger.Error("project classifier history", "error", err)

			interval = time.Minute
		} else if done {
			days := s.currentConfig().AnalyticsRetentionDays
			if days <= 0 {
				days = 180
			}

			before := time.Now().UTC().AddDate(0, 0, -days)

			_, expireClassifierInputsErr := s.store.ExpireClassifierInputs(ctx, before)
			if expireClassifierInputsErr != nil {
				s.logger.Error("expire classifier inputs", "error", expireClassifierInputsErr)
			}

			count, err := s.store.RedactClassificationDocuments(ctx, before)
			if err != nil {
				s.logger.Error("expire legacy classifier inputs", "error", err)
			}

			if count < 100 {
				interval = time.Minute
			}
		}

		timer.Reset(interval)
	}
}
