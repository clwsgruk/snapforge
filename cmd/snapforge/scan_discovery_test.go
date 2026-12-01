package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/scan"
)

func TestDiscoverCommandWritesOriginalManifestAndMatrix(t *testing.T) {
	client := &fakeWorkerGitHub{inventory: "org: snapcrafters\nrepos:\n  - name: alpha\n  - name: beta\n"}
	directory := t.TempDir()

	manifestPath := filepath.Join(directory, "manifest.json")
	failurePath := filepath.Join(directory, "failure.json")
	outputPath := filepath.Join(directory, "github-output")

	t.Setenv("GITHUB_TOKEN", "test-token")

	err := executeWorkerCommand(t, testWorkerDependencies(client, nil),
		"discover", "--scan-id=scan-100", "--batch-size=1", "--run-attempt=3",
		"--manifest-output="+manifestPath, "--failure-output="+failurePath, "--github-output="+outputPath)
	if err != nil {
		t.Fatalf("discover command: %v", err)
	}

	manifestData, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}

	manifest, err := scan.DecodeManifest(manifestData)
	if err != nil || len(manifest.Batches) != 2 || client.calls != 1 {
		t.Fatalf("manifest=%#v calls=%d err=%v", manifest, client.calls, err)
	}

	outputs, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read GitHub outputs: %v", err)
	}

	text := string(outputs)
	if !strings.Contains(text, "discovered=true\n") || !strings.Contains(text, "manifest-attempt=3\n") ||
		!strings.Contains(text, `matrix={"include":[{"batch_id":"batch-0001"},{"batch_id":"batch-0002"}]}`) {
		t.Fatalf("unexpected GitHub outputs: %s", text)
	}

	if strings.Contains(text, `"repositories"`) {
		t.Fatalf("matrix contains repository details instead of batch IDs: %s", text)
	}
}

func TestDiscoverCommandReusesOriginalManifestWithoutGitHub(t *testing.T) {
	t.Setenv("GITHUB_RUN_ATTEMPT", "7")

	directory := t.TempDir()
	originalPath := filepath.Join(directory, "original.json")
	original := writeScanManifest(t, originalPath, "scan-100")
	outputPath := filepath.Join(directory, "reused.json")
	outputsPath := filepath.Join(directory, "outputs")

	dependencies := testWorkerDependencies(nil, nil)
	dependencies.newGitHub = func(github.Options) (workerGitHub, error) {
		t.Fatal("manifest reuse initialized GitHub")

		return nil, nil
	}

	err := executeWorkerCommand(t, dependencies, "discover", "--scan-id=scan-100", "--run-attempt=1",
		"--manifest-input="+originalPath, "--manifest-output="+outputPath,
		"--failure-output="+filepath.Join(directory, "failure.json"), "--github-output="+outputsPath)
	if err != nil {
		t.Fatalf("reuse original manifest: %v", err)
	}

	reusedData, err := os.ReadFile(outputPath)
	if err != nil || !bytes.Equal(original, reusedData) {
		t.Fatalf("reused manifest matches original = %t, err = %v", bytes.Equal(original, reusedData), err)
	}

	outputs, err := os.ReadFile(outputsPath)
	if err != nil || !strings.Contains(string(outputs), "discovered=true\n") || !strings.Contains(string(outputs), "manifest-attempt=1\n") {
		t.Fatalf("unexpected reused discovery outputs: %s, %v", outputs, err)
	}
}

func TestDiscoverCommandTreatsAnEmptyManifestPathAsFresh(t *testing.T) {
	for _, test := range []struct {
		name    string
		args    []string
		ambient string
		want    string
	}{
		{name: "grouped omitted path", args: []string{"scan", "discover"}, ambient: "4", want: "4"},
		{name: "grouped empty path", args: []string{"scan", "discover", "--manifest-input", ""}, ambient: "4", want: "4"},
		{name: "legacy historical empty path", args: []string{"discover", "--manifest-input=", "--run-attempt=2"}, ambient: "4", want: "2"},
		{name: "legacy absent attempt defaults to one", args: []string{"discover"}, want: "1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("GITHUB_RUN_ATTEMPT", test.ambient)

			client := &fakeWorkerGitHub{inventory: "org: snapcrafters\nrepos:\n  - name: example\n"}
			directory := t.TempDir()
			outputPath := filepath.Join(directory, "manifest.json")
			outputsPath := filepath.Join(directory, "outputs")
			args := slices.Clone(test.args)
			args = append(args, "--scan-id=scan-100", "--manifest-output="+outputPath,
				"--failure-output="+filepath.Join(directory, "failure.json"), "--github-output="+outputsPath)

			err := executeWorkerCommand(t, testWorkerDependencies(client, nil), args...)
			if err != nil || client.calls != 1 {
				t.Fatalf("fresh discovery called GitHub %d times, err = %v", client.calls, err)
			}

			manifest, err := scan.ReadManifest(outputPath)
			if err != nil || manifest.ScanID != "scan-100" {
				t.Fatalf("fresh discovery manifest = %#v, err = %v", manifest, err)
			}

			outputs, err := os.ReadFile(outputsPath)
			if err != nil || !strings.Contains(string(outputs), "manifest-attempt="+test.want+"\n") {
				t.Fatalf("fresh discovery outputs = %q, want attempt %s, err = %v", outputs, test.want, err)
			}
		})
	}
}

func TestDiscoverCommandRejectsInvalidRetryBeforeEffects(t *testing.T) {
	for _, command := range []string{"grouped", "legacy"} {
		t.Run(command, func(t *testing.T) {
			args := []string{"discover"}
			if command == "grouped" {
				args = []string{"scan", "discover"}
			}

			for _, test := range []struct {
				name    string
				attempt []string
				want    string
			}{
				{name: "missing", attempt: []string{"--run-attempt=2"}, want: "read original manifest"},
				{name: "unreadable", attempt: []string{"--run-attempt=2"}, want: "read original manifest"},
				{name: "oversized", attempt: []string{"--run-attempt=2"}, want: "exceeds the size limit"},
				{name: "empty", attempt: []string{"--run-attempt=2"}, want: "invalid scan manifest"},
				{name: "malformed", attempt: []string{"--run-attempt=2"}, want: "invalid scan manifest"},
				{name: "other scan", attempt: []string{"--run-attempt=2"}, want: "scan ID mismatch"},
				{name: "ambient attempt", want: "explicit positive --run-attempt"},
				{name: "zero attempt", attempt: []string{"--run-attempt=0"}, want: "explicit positive --run-attempt"},
				{name: "negative attempt", attempt: []string{"--run-attempt=-1"}, want: "explicit positive --run-attempt"},
			} {
				t.Run(test.name, func(t *testing.T) {
					assertDiscoverRetryRejected(t, args, test.name, test.attempt, test.want)
				})
			}
		})
	}
}

func assertDiscoverRetryRejected(t *testing.T, command []string, name string, attempt []string, want string) {
	t.Helper()
	t.Setenv("GITHUB_RUN_ATTEMPT", "4")

	directory := t.TempDir()
	input := setupInvalidDiscoveryRetry(t, directory, name)

	args := slices.Clone(command)
	args = append(args, attempt...)
	args = append(args, "--quiet", "--scan-id=scan-100", "--manifest-input="+input)

	outputs := map[string]string{
		"--manifest-output": filepath.Join(directory, "manifest.json"),
		"--failure-output":  filepath.Join(directory, "failure.json"),
		"--github-output":   filepath.Join(directory, "outputs"),
	}
	for flag, path := range outputs {
		args = append(args, flag+"="+path)
		if err := os.WriteFile(path, []byte("existing output"), 0o600); err != nil {
			t.Fatalf("write existing %s: %v", flag, err)
		}
	}

	dependencies := testWorkerDependencies(nil, nil)
	dependencies.newGitHub = func(github.Options) (workerGitHub, error) {
		t.Fatal("a rejected retry initialized GitHub")

		return nil, nil
	}

	stderr, err := captureWorkerStderr(t, dependencies, args...)
	if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(stderr, want) {
		t.Fatalf("discovery retry error = %v, stderr = %q, want %q", err, stderr, want)
	}

	if strings.Contains(stderr, "REST requests") {
		t.Fatalf("quiet retry emitted a request count: %q", stderr)
	}

	for flag, path := range outputs {
		data, readErr := os.ReadFile(path)
		if readErr != nil || string(data) != "existing output" {
			t.Errorf("retry changed existing %s to %q, err = %v", flag, data, readErr)
		}
	}
}

func setupInvalidDiscoveryRetry(t *testing.T, directory, name string) string {
	t.Helper()

	path := filepath.Join(directory, "input.json")

	switch name {
	case "missing":
		return path
	case "unreadable":
		return directory
	case "empty":
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatalf("write empty manifest: %v", err)
		}
	case "malformed":
		if err := os.WriteFile(path, []byte("not a manifest"), 0o600); err != nil {
			t.Fatalf("write malformed manifest: %v", err)
		}
	case "oversized":
		file, err := os.Create(path)
		if err != nil {
			t.Fatalf("create oversized manifest: %v", err)
		}

		if err := errors.Join(file.Truncate(scan.MaxManifestBytes+1), file.Close()); err != nil {
			t.Fatalf("write oversized manifest: %v", err)
		}
	case "other scan":
		writeScanManifest(t, path, "scan-101")
	default:
		writeScanManifest(t, path, "scan-100")
	}

	return path
}

func TestDiscoverFailureArtifactDoesNotExposeNetworkError(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		secret := "ghp_" + hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9]{36}`, true))
		client := &fakeWorkerGitHub{err: fmt.Errorf("%w: %s", io.ErrUnexpectedEOF, secret)}
		directory := t.TempDir()
		manifestPath := filepath.Join(directory, "manifest.json")
		failurePath := filepath.Join(directory, "failure.json")
		outputPath := filepath.Join(directory, "github-output")

		stderr, err := captureWorkerStderr(t, testWorkerDependencies(client, nil),
			"discover", "--quiet", "--scan-id=scan-failure", "--manifest-output="+manifestPath,
			"--failure-output="+failurePath, "--github-output="+outputPath)
		if err != nil || stderr != "" {
			ht.Fatalf("quiet discovery did not normalize the fetch failure: err = %v, stderr = %q", err, stderr)
		}

		failureData, err := os.ReadFile(failurePath)
		if err != nil {
			ht.Fatalf("read failure artifact: %v", err)
		}

		if _, err := scan.DecodeDiscoveryFailure(failureData); err != nil {
			ht.Fatalf("decode failure artifact: %v", err)
		}

		outputs, err := os.ReadFile(outputPath)
		if err != nil {
			ht.Fatalf("read failure outputs: %v", err)
		}

		if strings.Contains(string(failureData), secret) || strings.Contains(string(outputs), secret) ||
			!strings.Contains(string(outputs), "discovered=false\n") {
			ht.Fatal("network credential survived discovery failure normalization")
		}

		if _, err := os.Stat(manifestPath); !errors.Is(err, os.ErrNotExist) {
			ht.Fatal("failed discovery left a manifest behind")
		}
	}, hegel.WithTestCases(20))
}

func TestDiscoverQuietPreservesManifestAndStepOutputs(t *testing.T) {
	client := &fakeWorkerGitHub{inventory: "org: snapcrafters\nrepos:\n  - name: example\n"}
	dependencies := testWorkerDependencies(client, nil)

	normalManifest, normalOutputs, normalStderr := runDiscoveryWithCount(t, dependencies, false)
	quietManifest, quietOutputs, quietStderr := runDiscoveryWithCount(t, dependencies, true)

	if normalStderr != monitorRequestCount || quietStderr != "" {
		t.Fatalf("discovery stderr with default = %q and --quiet = %q", normalStderr, quietStderr)
	}

	if !bytes.Equal(normalManifest, quietManifest) || !bytes.Equal(normalOutputs, quietOutputs) {
		t.Fatalf("quiet discovery changed manifest or step outputs: default = %q, quiet = %q", normalOutputs, quietOutputs)
	}
}

func runDiscoveryWithCount(t *testing.T, dependencies workerDependencies, quiet bool) (manifest, outputs []byte, stderr string) {
	t.Helper()

	directory := t.TempDir()
	manifestPath := filepath.Join(directory, "manifest.json")
	outputsPath := filepath.Join(directory, "outputs")

	args := []string{
		"scan", "discover", "--scan-id=scan-100", "--run-attempt=2",
		"--manifest-output=" + manifestPath, "--failure-output=" + filepath.Join(directory, "failure.json"), "--github-output=" + outputsPath,
	}
	if quiet {
		args = append(args, "--quiet")
	}

	stderr, err := captureWorkerStderr(t, dependencies, args...)
	if err != nil {
		t.Fatalf("discover fixture: %v (%s)", err, stderr)
	}

	manifest, err = os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}

	outputs, err = os.ReadFile(outputsPath)
	if err != nil {
		t.Fatalf("read step outputs: %v", err)
	}

	return manifest, outputs, stderr
}

func TestDiscoverCommandUsesEarlierArtifactCoordinates(t *testing.T) {
	t.Setenv("GITHUB_REPOSITORY", "clwsgruk/snapforge")
	t.Setenv("GITHUB_RUN_ID", "100")
	t.Setenv("GITHUB_RUN_ATTEMPT", "5")

	root := t.TempDir()
	prior := filepath.Join(root, "prior")

	downloaded := filepath.Join(prior, "monitor-100-attempt-3-discovery")
	if err := os.MkdirAll(downloaded, 0o700); err != nil {
		t.Fatalf("create downloaded discovery artifact: %v", err)
	}

	original := writeScanManifest(t, filepath.Join(downloaded, "manifest.json"), "scan-100")
	t.Setenv("GITHUB_OUTPUT", filepath.Join(root, "step-outputs"))

	dependencies := testWorkerDependencies(nil, nil)
	dependencies.newGitHub = func(github.Options) (workerGitHub, error) {
		t.Fatal("retry should not contact GitHub with an available prior manifest")

		return nil, nil
	}

	err := executeWorkerCommand(t, dependencies, "scan", "discover", "--work-dir", root,
		"--prior-discovery-dir", prior, "--prior-download-outcome", "success")
	if err != nil {
		t.Fatalf("discover from prior artifact: %v", err)
	}

	manifest, err := os.ReadFile(filepath.Join(root, "discovery", "manifest.json"))
	if err != nil || !bytes.Equal(original, manifest) {
		t.Fatalf("reused manifest matches original = %t, err = %v", bytes.Equal(original, manifest), err)
	}

	outputs, err := os.ReadFile(filepath.Join(root, "step-outputs"))
	if err != nil || !strings.Contains(string(outputs), "manifest-attempt=3\n") {
		t.Fatalf("outputs = %s, err = %v", outputs, err)
	}
}
