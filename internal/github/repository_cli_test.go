package github

import (
	"slices"
	"testing"
)

func TestCommandEnvironmentDropsRepositoryRedirection(t *testing.T) {
	got := CommandEnvironment([]string{"SNAPFORGE_WORKFLOW_PAT=workflow", "GIT_DIR=/project/.git", "GIT_WORK_TREE=/project", "GIT_INDEX_FILE=/project/.git/index", "GH_TOKEN=token", "GIT_AUTHOR_NAME=clwsgruk", "PATH=/usr/bin"})

	want := []string{"GH_TOKEN=token", "GIT_AUTHOR_NAME=clwsgruk", "PATH=/usr/bin"}
	if !slices.Equal(got, want) {
		t.Errorf("CommandEnvironment() = %q, want %q", got, want)
	}
}

func TestContributionCLIReplacesAmbientCredentials(t *testing.T) {
	env := []string{
		"GITHUB_TOKEN=controller", "GH_TOKEN=ambient", "SNAPFORGE_TARGET_PAT=staging", "SNAPFORGE_CONTRIBUTION_PAT=contribution",
		"SNAPFORGE_WORKFLOW_PAT=workflow", "PATH=/usr/bin", "GIT_DIR=/should-not-leak",
	}

	got := (RepositoryCLI{AuthToken: "contribution"}).environment(env)
	if !slices.Equal(got, []string{"PATH=/usr/bin", "GH_TOKEN=contribution"}) {
		t.Fatalf("unexpected scoped subprocess environment: %q", got)
	}
}
