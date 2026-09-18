package maintenance

import "github.com/clwsgruk/snapforge/internal/features/triage"

func bypassesAutomaticRerunBudget(recovery triage.RecoveryPolicy) bool {
	return recovery == triage.RecoveryGitHubTimeout || recovery == triage.RecoverySnapcraftBadRequest
}
