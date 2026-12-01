package validation

// NewParity builds the local parity suite used inside the trusted validator guest.
func NewParity() (*Registry, error) {
	runner := LocalCommandRunner{}

	return New(
		WorkflowValidator{Runner: runner},
		ArchitectureValidator{},
		SnapBuildValidator{Runner: runner, RequireGuestSpread: true},
		DesktopEntryValidator{Runner: runner},
	)
}
