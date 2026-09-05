package dashboard

import "github.com/clwsgruk/snapcrafters-monitor/internal/harness"

// ActionSourceProvider resolves immutable source evidence for an action execution.
// An empty URL indicates unavailable evidence and must not fall back to a newer run.
type ActionSourceProvider interface {
	ActionSourceURL(executionID, repository, findingID string) string
}

func (s *Service) actionSources(actions []harness.ActionItem) map[string]string {
	sources := make(map[string]string)
	provider, ok := s.executions.(ActionSourceProvider)
	for _, action := range actions {
		if action.State != harness.ActionPending {
			continue
		}
		sources[action.ID] = ""
		if ok && action.ExecutionID != "" {
			sources[action.ID] = provider.ActionSourceURL(action.ExecutionID, action.Repository, action.FindingID)
		}
	}
	return sources
}
