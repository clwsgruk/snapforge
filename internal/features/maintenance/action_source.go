package maintenance

import "github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"

// ActionSourceURL returns the source attempt from the action execution's original
// input and immutable observation. A newer finding or GitHub rerun cannot move it.
// Unavailable or mismatched evidence yields no link, never a latest-attempt guess.
func (s *Service) ActionSourceURL(executionID, repository, findingID string) string {
	var input findingInput
	if err := s.engine.ReadInput(executionID, &input); err != nil {
		s.logger.Debug("action source input unavailable", "execution_id", executionID, "error", err)
		return ""
	}
	if input.Finding.Repository != repository || input.Finding.ID != findingID {
		return ""
	}
	if input.Finding.Kind != "failed-run" {
		return input.Finding.SourceURL
	}
	if input.ObservationRef == "" {
		input.ObservationRef = input.Finding.ObservationRef
	}
	if input.RunID <= 0 || input.RunAttempt <= 0 || input.HeadSHA == "" {
		observation := map[string]any{}
		if err := s.store.ReadDocument(s.engine.Context(), input.ObservationRef, &observation); err != nil {
			s.logger.Debug("action source observation unavailable", "execution_id", executionID, "error", err)
			return ""
		}
		var err error
		input, err = hydrateRunCoordinates(input, observation)
		if err != nil {
			s.logger.Debug("action source attempt unavailable", "execution_id", executionID, "error", err)
			return ""
		}
	}
	return (snapshot.WorkflowRun{Repository: repository, ID: input.RunID, Attempt: input.RunAttempt}).AttemptURL()
}
