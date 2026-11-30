package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/features/collection"
	"github.com/clwsgruk/snapforge/internal/github"
)

type fakeWorkerGitHub struct {
	inventory string
	err       error
	calls     int
}

func (f *fakeWorkerGitHub) RawContents(context.Context, string, string, string) ([]byte, error) {
	f.calls++

	return []byte(f.inventory), f.err
}

func (*fakeWorkerGitHub) Get(context.Context, string, any) error { return nil }

func (*fakeWorkerGitHub) JobLog(context.Context, string, string) (string, error) { return "", nil }

func testWorkerDependencies(client workerGitHub, clientErr error) workerDependencies {
	return workerDependencies{
		newGitHub: func(github.Options) (workerGitHub, error) { return client, clientErr },
		now:       func() time.Time { return time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC) },
	}
}

func executeWorkerCommand(t *testing.T, dependencies workerDependencies, args ...string) error {
	t.Helper()

	command := newRootCommandWithDependencies(dependencies)
	command.SetArgs(args)
	command.SetOut(io.Discard)
	command.SetErr(io.Discard)

	return command.Execute()
}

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

	manifest, err := collection.DecodeManifest(manifestData)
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

func TestDiscoverFailureArtifactDoesNotExposeNetworkError(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		secret := "ghp_" + hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9]{36}`, true))
		client := &fakeWorkerGitHub{err: fmt.Errorf("%w: %s", io.ErrUnexpectedEOF, secret)}
		directory := t.TempDir()
		manifestPath := filepath.Join(directory, "manifest.json")
		failurePath := filepath.Join(directory, "failure.json")
		outputPath := filepath.Join(directory, "github-output")

		err := executeWorkerCommand(t, testWorkerDependencies(client, nil),
			"discover", "--scan-id=scan-failure", "--manifest-output="+manifestPath,
			"--failure-output="+failurePath, "--github-output="+outputPath)
		if err != nil {
			ht.Fatalf("discover failure was not normalized: %v", err)
		}

		failureData, err := os.ReadFile(failurePath)
		if err != nil {
			ht.Fatalf("read failure artifact: %v", err)
		}

		if _, err := collection.DecodeDiscoveryFailure(failureData); err != nil {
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

func TestScanNormalizeFailureNeedsNoGitHubToken(t *testing.T) {
	manifest, err := collection.NewManifest(collection.DiscoverRequest{ScanID: "scan-normalize", FetchedAt: time.Now()},
		collection.DefaultTokenatorRepository, collection.DefaultTokenatorPath,
		[]byte("org: snapcrafters\nrepos:\n  - name: example\n"))
	if err != nil {
		t.Fatalf("build manifest: %v", err)
	}

	manifestData, err := manifest.Encode()
	if err != nil {
		t.Fatalf("encode manifest: %v", err)
	}

	directory := t.TempDir()

	manifestPath := filepath.Join(directory, "manifest.json")
	if err := os.WriteFile(manifestPath, manifestData, 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	dependencies := testWorkerDependencies(nil, io.ErrUnexpectedEOF)
	outputPath := filepath.Join(directory, "normalized.json")

	err = executeWorkerCommand(t, dependencies, "scan", "--normalize", "--manifest="+manifestPath,
		"--batch-id=batch-0001", "--run-attempt=2", "--step-outcome=failure",
		"--input="+filepath.Join(directory, "missing.json"), "--output="+outputPath)
	if err != nil {
		t.Fatalf("normalize scan: %v", err)
	}

	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read normalized result: %v", err)
	}

	result, err := collection.DecodeBatchResult(data)
	if err != nil || result.Complete() || result.Repositories[0].Complete {
		t.Fatalf("normalized result=%#v err=%v", result, err)
	}
}

func TestReconcileCommandWritesCoverageAndRoutes(t *testing.T) {
	manifest, err := collection.NewManifest(collection.DiscoverRequest{ScanID: "scan-reconcile", FetchedAt: time.Now()},
		collection.DefaultTokenatorRepository, collection.DefaultTokenatorPath,
		[]byte("org: snapcrafters\nrepos:\n  - name: example\n"))
	if err != nil {
		t.Fatalf("build manifest: %v", err)
	}

	manifestData, err := manifest.Encode()
	if err != nil {
		t.Fatalf("encode manifest: %v", err)
	}

	directory := t.TempDir()

	manifestPath := filepath.Join(directory, "manifest.json")
	if err := os.WriteFile(manifestPath, manifestData, 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	coveragePath := filepath.Join(directory, "coverage.json")
	routesPath := filepath.Join(directory, "routes.json")

	err = executeWorkerCommand(t, testWorkerDependencies(nil, nil), "reconcile", "--scan-id=scan-reconcile",
		"--manifest="+manifestPath, "--discovery-failure="+filepath.Join(directory, "missing-failure.json"),
		"--results="+filepath.Join(directory, "missing-results"), "--coverage-output="+coveragePath, "--routes-output="+routesPath)
	if err != nil {
		t.Fatalf("reconcile command: %v", err)
	}

	coverageData, err := os.ReadFile(coveragePath)
	if err != nil {
		t.Fatalf("read coverage: %v", err)
	}

	var coverage collection.ScanCoverage
	if err := json.Unmarshal(coverageData, &coverage); err != nil {
		t.Fatalf("decode coverage: %v", err)
	}

	if len(coverage.Batches) != 1 || len(coverage.Batches[0].ReturnedRepositories) != 0 {
		t.Fatalf("missing results were returned: %#v", coverage)
	}

	routesData, err := os.ReadFile(routesPath)
	if err != nil {
		t.Fatalf("read routes: %v", err)
	}

	if _, err := collection.DecodeRoutes(routesData); err != nil {
		t.Fatalf("decode routes: %v", err)
	}
}

func TestGitHubOutputValueCannotInjectAnotherOutput(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		value := hegel.Draw(ht, hegel.Text().MaxSize(100))

		path := filepath.Join(t.TempDir(), "outputs")
		if err := appendGitHubOutputs(path, map[string]string{"value": value}); err != nil {
			ht.Fatalf("append GitHub output: %v", err)
		}

		data, err := os.ReadFile(path)
		if err != nil {
			ht.Fatalf("read GitHub output: %v", err)
		}

		if strings.Count(string(data), "\n") != 1 || strings.Contains(string(data), "\r") {
			ht.Fatal("output value injected a raw line break")
		}

		encoded := strings.TrimSuffix(strings.TrimPrefix(string(data), "value="), "\n")

		decoded := strings.NewReplacer("%0A", "\n", "%0D", "\r", "%25", "%").Replace(encoded)
		if decoded != value {
			ht.Fatal("output escaping did not round trip")
		}
	})
}
