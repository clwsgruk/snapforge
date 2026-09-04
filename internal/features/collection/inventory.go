package collection

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

type tokenatorTrack struct {
	Name        string `json:"name" yaml:"name"`
	Branch      string `json:"branch" yaml:"branch"`
	Environment string `json:"environment" yaml:"environment"`
}

type tokenatorRepository struct {
	Name   string           `json:"name"`
	Snaps  []string         `json:"snaps"`
	Tracks []tokenatorTrack `json:"tracks"`
}

type tokenatorConfig struct {
	Organisation string                `json:"org"`
	Repositories []tokenatorRepository `json:"repos"`
}

var defaultTokenatorTrack = tokenatorTrack{Name: "latest", Branch: "candidate", Environment: "Candidate Branch"}

var skippedTokenatorRepositories = map[string]bool{
	"snapcrafters": true, "tokenator": true, "latest": true, "lts": true,
	"dev": true, "candidate": true, "stable": true, "edge": true,
}

var repositoryNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

func parseTokenatorConfig(text string) (tokenatorConfig, []string) {
	empty := tokenatorConfig{Repositories: []tokenatorRepository{}}
	if strings.TrimSpace(text) == "" {
		return empty, []string{"tokenator.yaml is empty or unavailable"}
	}
	var root any
	if err := yaml.Unmarshal([]byte(text), &root); err != nil {
		return empty, []string{"tokenator.yaml is not valid YAML: " + yamlErrorKind(err)}
	}
	entries, organisation, problem := tokenatorEntries(root)
	if problem != "" {
		return empty, []string{problem}
	}
	errors := make([]string, 0)
	repositories := make([]tokenatorRepository, 0, len(entries))
	seen := make(map[string]bool)
	for index, entry := range entries {
		repository, ok := parseTokenatorEntry(entry, &errors)
		if !ok {
			errors = append(errors, fmt.Sprintf("entry %d has an unrecognised shape", index))
			continue
		}
		if seen[repository.Name] {
			errors = append(errors, fmt.Sprintf("entry %q is duplicated", repository.Name))
			continue
		}
		seen[repository.Name] = true
		repositories = append(repositories, repository)
	}
	slices.SortFunc(repositories, func(left, right tokenatorRepository) int { return strings.Compare(left.Name, right.Name) })
	return tokenatorConfig{Organisation: organisation, Repositories: repositories}, errors
}

func parseTokenatorRepositories(text string) []string {
	config, _ := parseTokenatorConfig(text) // Compatibility callers consume valid repository names despite unrelated entry errors.
	names := make([]string, 0, len(config.Repositories))
	for _, repository := range config.Repositories {
		if !skippedTokenatorRepositories[repository.Name] {
			names = append(names, repository.Name)
		}
	}
	slices.Sort(names)
	return names
}

func tokenatorEntries(root any) ([]any, string, string) {
	switch value := root.(type) {
	case []any:
		return value, "", ""
	case map[string]any:
		organisation := cleanScalar(value["org"])
		for _, key := range []string{"repos", "repositories", "snaps"} {
			if entries, ok := value[key].([]any); ok {
				return entries, organisation, ""
			}
		}
		return nil, "", "tokenator.yaml has no repos/repositories/snaps list"
	default:
		return nil, "", "tokenator.yaml top level is not a mapping or list"
	}
}

func parseTokenatorEntry(entry any, errors *[]string) (tokenatorRepository, bool) {
	var name string
	body := map[string]any{}
	switch value := entry.(type) {
	case string:
		name = cleanScalar(value)
	case map[string]any:
		name = cleanScalar(firstValue(value, "name", "repo", "repository"))
		if name != "" {
			body = value
		} else if len(value) == 1 {
			for key, nested := range value {
				name = cleanScalar(key)
				if mapping, ok := nested.(map[string]any); ok {
					body = mapping
				}
			}
		} else {
			return tokenatorRepository{}, false
		}
	default:
		return tokenatorRepository{}, false
	}
	name = strings.TrimPrefix(name, "snapcrafters/")
	if name == "" || !repositoryNamePattern.MatchString(name) {
		return tokenatorRepository{}, false
	}
	snaps := scalarList(body["snaps"])
	if len(snaps) == 0 {
		snaps = []string{name}
	}
	tracks := parseTokenatorTracks(body["tracks"], errors, name)
	return tokenatorRepository{Name: name, Snaps: snaps, Tracks: tracks}, true
}

func parseTokenatorTracks(value any, errors *[]string, repository string) []tokenatorTrack {
	if value == nil {
		return []tokenatorTrack{defaultTokenatorTrack}
	}
	items, ok := value.([]any)
	if !ok {
		*errors = append(*errors, fmt.Sprintf("entry %q: tracks is not a list", repository))
		return []tokenatorTrack{defaultTokenatorTrack}
	}
	tracks := make([]tokenatorTrack, 0, len(items))
	for _, item := range items {
		switch track := item.(type) {
		case map[string]any:
			name := cleanScalar(track["name"])
			if name == "" {
				*errors = append(*errors, fmt.Sprintf("entry %q: track without a name", repository))
				continue
			}
			tracks = append(tracks, tokenatorTrack{Name: name, Branch: cleanScalar(track["branch"]), Environment: cleanScalar(track["environment"])})
		default:
			if scalar := cleanScalar(track); scalar != "" {
				tracks = append(tracks, tokenatorTrack{Name: scalar})
			} else {
				*errors = append(*errors, fmt.Sprintf("entry %q: unrecognised track shape", repository))
			}
		}
	}
	if len(tracks) == 0 {
		return []tokenatorTrack{defaultTokenatorTrack}
	}
	return tracks
}

func cleanScalar(value any) string {
	switch value.(type) {
	case nil, map[string]any, []any:
		return ""
	}
	return strings.Trim(strings.TrimSpace(fmt.Sprint(value)), `"'`)
}

func scalarList(value any) []string {
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	result := make([]string, 0, len(items))
	for _, item := range items {
		if scalar := cleanScalar(item); scalar != "" {
			result = append(result, scalar)
		}
	}
	return result
}

func firstValue(mapping map[string]any, keys ...string) any {
	for _, key := range keys {
		if value := mapping[key]; cleanScalar(value) != "" {
			return value
		}
	}
	return nil
}

func yamlErrorKind(_ error) string {
	return "ParserError"
}
