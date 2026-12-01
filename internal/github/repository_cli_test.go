package github

import (
	"slices"
	"testing"
)

func TestCommandEnvironmentDropsRepositoryRedirection(t *testing.T) {
	got := CommandEnvironment([]string{"GIT_DIR=/project/.git", "GIT_WORK_TREE=/project", "GIT_INDEX_FILE=/project/.git/index", "GH_TOKEN=token", "GIT_AUTHOR_NAME=clwsgruk", "PATH=/usr/bin"})

	want := []string{"GH_TOKEN=token", "GIT_AUTHOR_NAME=clwsgruk", "PATH=/usr/bin"}
	if !slices.Equal(got, want) {
		t.Errorf("CommandEnvironment() = %q, want %q", got, want)
	}
}
