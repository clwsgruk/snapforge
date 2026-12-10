package agent

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Mount only the model CLI fixture. The image supplies the entrypoint, profiles,
// interpreter for the fixture, and the target's working tools.
func mountTestOpenCode(t *testing.T, args []string, script string) []string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "opencode")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	return slices.Insert(args, len(args)-2, "--mount", dockerBind(path, "/usr/local/bin/opencode", true))
}

// TestPackagedAgent is run by image CI without a provider or target credential.
func TestPackagedAgent(t *testing.T) {
	image := os.Getenv("SNAPFORGE_TEST_AGENT_IMAGE")
	if image == "" {
		t.Skip("requires the packaged agent image")
	}

	keyDir := privateSandboxFixture(t)
	if _, err := PrepareCredential(keyDir, "synthetic-image-test-key"); err != nil {
		t.Fatal(err)
	}

	profile, err := NewOpenCodeProfile(image, keyDir, time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	task := Task{
		Repository: "snapcrafters/cumulonimbus", BaseSHA: "4a59a9615cd011e31828a447bf11dc28999b656a",
		RepositoryRef: "/workspace", OutputContract: MaintenanceResultContract,
	}

	checkout := t.TempDir()
	if err := PrepareClassificationCheckout(t.Context(), task.Repository, task.BaseSHA, checkout); err != nil {
		t.Fatal(err)
	}

	for _, purpose := range []Purpose{Classify, Remediate} {
		t.Run(string(purpose), func(t *testing.T) {
			task.Purpose = purpose
			runPackagedTask(t, RunInput{Profile: profile, Task: task, Workspace: checkout})
		})
	}
}

func runPackagedTask(t *testing.T, input RunInput) {
	t.Helper()

	dir, provider, err := prepareAttemptOutput(t.TempDir(), input.Task)
	if err != nil {
		t.Fatal(err)
	}

	before, err := metadataSnapshot(input.Workspace)
	if err != nil {
		t.Fatal(err)
	}

	args, err := containerArguments(input.Profile, input.Workspace, provider, "snapforge-image-"+string(input.Task.Purpose), input.Task.Purpose == Classify)
	if err != nil {
		t.Fatal(err)
	}

	args = mountTestOpenCode(t, args, packagedOpenCode)
	args = slices.Insert(args, len(args)-2, "--network=none")

	ctx, cancel := context.WithTimeout(t.Context(), input.Profile.timeout)
	defer cancel()

	if output, err := dockerCommand(ctx, args...).CombinedOutput(); err != nil {
		t.Fatalf("packaged agent: %v: %s", err, output)
	}

	result, err := collectAgentOutput(ctx, input, input.Workspace, dir, provider, before)
	if err != nil || result.validatedFor != input.Task.Purpose || result.Status != ResultCompleted {
		t.Fatalf("packaged host result: status=%s, error=%v", result.Status, err)
	}

	if input.Task.Purpose == Classify {
		if result.Disposition != "unknown" || result.PatchPath != "" {
			t.Fatal("expected a classification of the unmodified checkout")
		}

		return
	}

	patch, err := os.ReadFile(result.PatchPath)
	if err != nil || !bytes.Contains(patch, []byte("+version: '1.28.3'")) || !bytes.Contains(patch, []byte("a/snap/snapcraft.yaml")) {
		t.Fatalf("repair did not produce the recipe version patch: %v", err)
	}
}

const packagedOpenCode = `#!/bin/sh
set -eu
cat >/dev/null
rg -q "^version: '1.28.2'$" snap/snapcraft.yaml
case " $* " in
  *' --agent triage '*)
    test ! -w snap/snapcraft.yaml
    printf '%s\n' '{"type":"text","part":{"messageID":"fixture","text":"{\"status\":\"completed\",\"summary\":\"Inspected the snap recipe.\",\"evidence\":[\"Version 1.28.2 is present.\"],\"disposition\":\"unknown\",\"confidence\":0.2}"}}'
    ;;
  *' --agent repair '*)
    sed -i "s/^version: '1.28.2'$/version: '1.28.3'/" snap/snapcraft.yaml
    git diff --check
    printf '%s\n' '{"status":"completed","summary":"Updated the snap version.","pr_title":"fix: update snap version","verification":["git diff --check"],"commits":[{"subject":"fix: update snap version","body":"Update the version in the snap recipe.","paths":["snap/snapcraft.yaml"]}]}' >/output/result.json
    ;;
  *) exit 1 ;;
esac
`
