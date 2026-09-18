package collection

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

type tokenatorTrack struct {
	Name        string `json:"name"        yaml:"name"`
	Branch      string `json:"branch"      yaml:"branch"`
	Environment string `json:"environment" yaml:"environment"`
}

type tokenatorRepository struct {
	Name   string           `json:"name"   yaml:"name"`
	Snaps  []string         `json:"snaps"  yaml:"snaps"`
	Tracks []tokenatorTrack `json:"tracks" yaml:"tracks"`
}

type tokenatorConfig struct {
	Organisation string                `json:"org"   yaml:"org"`
	Repositories []tokenatorRepository `json:"repos" yaml:"repos"`
}

var defaultTokenatorTrack = tokenatorTrack{Name: "latest", Branch: "candidate", Environment: "Candidate Branch"}

var repositoryNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

func parseTokenatorConfig(text string) (tokenatorConfig, []string) {
	empty := tokenatorConfig{Repositories: []tokenatorRepository{}}
	if strings.TrimSpace(text) == "" {
		return empty, []string{"tokenator.yaml is empty or unavailable"}
	}

	var config tokenatorConfig

	decoder := yaml.NewDecoder(strings.NewReader(text))
	decoder.KnownFields(true)

	decodeErr := decoder.Decode(&config)
	if decodeErr != nil {
		return empty, []string{"tokenator.yaml is not valid: " + yamlErrorKind(decodeErr)}
	}

	if strings.TrimSpace(config.Organisation) == "" {
		return empty, []string{"tokenator.yaml has no org"}
	}

	if config.Repositories == nil {
		return empty, []string{"tokenator.yaml has no repos list"}
	}

	problems := make([]string, 0)
	repositories := make([]tokenatorRepository, 0, len(config.Repositories))
	seen := make(map[string]bool)

	for index, repository := range config.Repositories {
		repository.Name = strings.TrimSpace(repository.Name)
		if repository.Name == "" || !repositoryNamePattern.MatchString(repository.Name) {
			problems = append(problems, fmt.Sprintf("entry %d has an invalid name", index))

			continue
		}

		if seen[repository.Name] {
			problems = append(problems, fmt.Sprintf("entry %q is duplicated", repository.Name))

			continue
		}

		seen[repository.Name] = true
		if len(repository.Snaps) == 0 {
			repository.Snaps = []string{repository.Name}
		}

		if len(repository.Tracks) == 0 {
			repository.Tracks = []tokenatorTrack{defaultTokenatorTrack}
		}

		for trackIndex, track := range repository.Tracks {
			if strings.TrimSpace(track.Name) == "" {
				problems = append(problems, fmt.Sprintf("entry %q: track %d has no name", repository.Name, trackIndex))
			}
		}

		repositories = append(repositories, repository)
	}

	slices.SortFunc(repositories, func(left, right tokenatorRepository) int { return strings.Compare(left.Name, right.Name) })

	return tokenatorConfig{Organisation: strings.TrimSpace(config.Organisation), Repositories: repositories}, problems
}

func tokenatorRepositoryNames(config tokenatorConfig) []string {
	names := make([]string, 0, len(config.Repositories))
	for _, repository := range config.Repositories {
		names = append(names, repository.Name)
	}

	return names
}

func yamlErrorKind(_ error) string {
	return "ParserError"
}
