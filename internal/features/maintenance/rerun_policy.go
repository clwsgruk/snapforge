package maintenance

import "github.com/clwsgruk/snapforge/internal/features/triage"

func bypassesAutomaticRerunBudget(recovery string) bool {
	return recovery == triage.RecoveryGitHubTimeout || recovery == triage.RecoverySnapcraftBadRequest
}
