package main

import (
	"fmt"

	"github.com/clwsgruk/snapcrafters-monitor/internal/agent"
	"github.com/clwsgruk/snapcrafters-monitor/internal/features/configuration"
)

// profileOptions resolves a fresh, detached settings snapshot for each dispatch.
// Running attempts keep their original options; saved changes affect later requests.
func profileOptions(baseline settings, service *configuration.Service) func(string) (agent.RuntimeOptions, error) {
	return func(name string) (agent.RuntimeOptions, error) {
		current, err := baseline.withConfiguration(service.Effective())
		if err != nil {
			return agent.RuntimeOptions{}, err
		}
		for _, profile := range current.AgentProfiles {
			if profile.Name == name {
				return profile.Options(), nil
			}
		}
		return agent.RuntimeOptions{}, fmt.Errorf("agent profile %q is not configured", name)
	}
}
