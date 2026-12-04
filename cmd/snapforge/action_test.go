package main

import (
	"errors"
	"testing"

	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestDirectActionRequiresBothOperatorIdentities(t *testing.T) {
	t.Setenv("GITHUB_REPOSITORY", "clwsgruk/snapforge")
	t.Setenv("GITHUB_RUN_ID", "1042")
	t.Setenv("GITHUB_RUN_ATTEMPT", "2")
	t.Setenv("GITHUB_EVENT_NAME", "workflow_dispatch")
	t.Setenv("GITHUB_WORKFLOW_REF", "clwsgruk/snapforge/.github/workflows/decision.yml@refs/heads/main")
	t.Setenv("GITHUB_ACTOR", operation.OperatorBot)
	t.Setenv("GITHUB_TRIGGERING_ACTOR", "a-human")

	if _, err := directActionRun(false); !errors.Is(err, errDirectActionRun) {
		t.Fatalf("human-triggered operator decision = %v", err)
	}

	t.Setenv("GITHUB_TRIGGERING_ACTOR", operation.OperatorBot)

	if _, err := directActionRun(false); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GITHUB_WORKFLOW_REF", "clwsgruk/snapforge/.github/workflows/monitor.yaml@refs/heads/main")

	if _, err := directActionRun(false); !errors.Is(err, errDirectActionRun) {
		t.Fatalf("monitor entered operator-only path: %v", err)
	}

	if _, err := directActionRun(true); err != nil {
		t.Fatal(err)
	}
}
