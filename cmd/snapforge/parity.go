package main

import (
	"github.com/clwsgruk/snapforge/internal/features/validation"
)

func newParityValidators() (*validation.Registry, error) {
	runner := validation.LocalCommandRunner{}

	return validation.New(
		validation.WorkflowValidator{Runner: runner},
		validation.ArchitectureValidator{},
		validation.SnapBuildValidator{Runner: runner, RequireGuestSpread: true},
		validation.DesktopEntryValidator{Runner: runner},
	)
}
