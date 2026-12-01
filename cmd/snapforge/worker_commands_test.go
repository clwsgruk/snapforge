package main

import (
	"bytes"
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
	"github.com/clwsgruk/snapforge/internal/operation"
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

func TestDiscoverCommandReusesOriginalManifestWithoutGitHub(t *testing.T) {
	original, err := collection.NewManifest(collection.DiscoverRequest{ScanID: "scan-100", FetchedAt: time.Now()},
		collection.DefaultTokenatorRepository, collection.DefaultTokenatorPath,
		[]byte("org: snapcrafters\nrepos:\n  - name: example\n"))
	if err != nil {
		t.Fatalf("build original manifest: %v", err)
	}

	data, err := original.Encode()
	if err != nil {
		t.Fatalf("encode original manifest: %v", err)
	}

	directory := t.TempDir()

	originalPath := filepath.Join(directory, "original.json")
	if err := os.WriteFile(originalPath, data, 0o600); err != nil {
		t.Fatalf("write original manifest: %v", err)
	}

	client := &fakeWorkerGitHub{err: io.ErrUnexpectedEOF}
	outputPath := filepath.Join(directory, "reused.json")
	outputsPath := filepath.Join(directory, "outputs")

	err = executeWorkerCommand(t, testWorkerDependencies(client, nil), "discover", "--scan-id=scan-100", "--run-attempt=1",
		"--manifest-input="+originalPath, "--manifest-output="+outputPath,
		"--failure-output="+filepath.Join(directory, "failure.json"), "--github-output="+outputsPath)
	if err != nil {
		t.Fatalf("reuse original manifest: %v", err)
	}

	reusedData, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read reused manifest: %v", err)
	}

	reused, err := collection.DecodeManifest(reusedData)
	if err != nil || reused.Inventory.Digest != original.Inventory.Digest || client.calls != 0 {
		t.Fatalf("reused manifest=%#v calls=%d err=%v", reused, client.calls, err)
	}

	outputs, err := os.ReadFile(outputsPath)
	if err != nil || !strings.Contains(string(outputs), "discovered=true\n") || !strings.Contains(string(outputs), "manifest-attempt=1\n") {
		t.Fatalf("unexpected reused discovery outputs: %s, %v", outputs, err)
	}
}

func TestDiscoverCommandFetchesWhenEarlierManifestIsAbsent(t *testing.T) {
	client := &fakeWorkerGitHub{inventory: "org: snapcrafters\nrepos:\n  - name: example\n"}
	directory := t.TempDir()
	manifestPath := filepath.Join(directory, "manifest.json")

	err := executeWorkerCommand(t, testWorkerDependencies(client, nil), "discover", "--scan-id=scan-100", "--run-attempt=2",
		"--manifest-input="+filepath.Join(directory, "absent.json"), "--manifest-output="+manifestPath,
		"--failure-output="+filepath.Join(directory, "failure.json"))
	if err != nil {
		t.Fatalf("discover with absent earlier manifest: %v", err)
	}

	if client.calls != 1 {
		t.Fatalf("inventory fetches = %d, want one after an absent manifest", client.calls)
	}

	if _, err := os.Stat(manifestPath); err != nil {
		t.Fatalf("new manifest was not written: %v", err)
	}
}

func TestDiscoverCommandRefusesUnreadableOrInvalidEarlierManifest(t *testing.T) {
	for _, test := range []struct {
		name string
		data []byte
	}{
		{name: "empty", data: []byte{}},
		{name: "malformed", data: []byte("not a manifest")},
		{name: "unreadable"},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := &fakeWorkerGitHub{inventory: "org: snapcrafters\nrepos:\n  - name: example\n"}
			directory := t.TempDir()

			inputPath := filepath.Join(directory, "input.json")
			if test.data != nil {
				if err := os.WriteFile(inputPath, test.data, 0o600); err != nil {
					t.Fatalf("write invalid earlier manifest: %v", err)
				}
			} else {
				inputPath = directory
			}

			err := executeWorkerCommand(t, testWorkerDependencies(client, nil), "discover", "--scan-id=scan-100", "--run-attempt=2",
				"--manifest-input="+inputPath, "--manifest-output="+filepath.Join(directory, "manifest.json"),
				"--failure-output="+filepath.Join(directory, "failure.json"))
			if err == nil {
				t.Fatal("invalid earlier manifest allowed a refetch")
			}

			if client.calls != 0 {
				t.Fatalf("inventory was refetched %d times after an invalid earlier manifest", client.calls)
			}
		})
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
	manifest, err := collection.NewManifest(collection.DiscoverRequest{ScanID: "scan-100", FetchedAt: time.Now()},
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
		"--batch-id=batch-0001", "--run-id=100", "--run-attempt=2", "--run-repository=clwsgruk/snapforge", "--request-id=req-scan", "--step-outcome=failure",
		"--input="+filepath.Join(directory, "missing.json"), "--output="+outputPath,
		"--detail-output="+filepath.Join(directory, "batch-detail.json"))
	if err != nil {
		t.Fatalf("normalize scan: %v", err)
	}

	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read normalized result: %v", err)
	}

	result, err := operation.Decode(data)
	if err != nil || result.Status != operation.StatusRunning || result.Outcome != "" || result.ScanBatch == nil || result.ScanBatch.Repositories[0].Complete || result.RequestID != "req-scan" {
		t.Fatalf("normalized result=%#v err=%v", result, err)
	}
}

func TestScanCommandsReadActionsContextAndShareJobPaths(t *testing.T) {
	client := &fakeWorkerGitHub{inventory: "org: snapcrafters\nrepos:\n  - name: example\n"}
	dependencies := testWorkerDependencies(client, nil)
	original := filepath.Join(t.TempDir(), "original")
	retry := filepath.Join(t.TempDir(), "retry")
	originalOutput := filepath.Join(t.TempDir(), "github-output-original")
	retryOutput := filepath.Join(t.TempDir(), "github-output-retry")

	t.Setenv("GITHUB_REPOSITORY", "clwsgruk/snapforge")
	t.Setenv("GITHUB_RUN_ID", "100")
	t.Setenv("GITHUB_RUN_ATTEMPT", "2")
	t.Setenv("GITHUB_OUTPUT", originalOutput)

	err := executeWorkerCommand(t, dependencies, "scan", "discover", "--work-dir", original)
	if err != nil {
		t.Fatalf("discover original manifest: %v", err)
	}

	manifestPath := filepath.Join(original, "discovery", "manifest.json")

	manifest, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read original manifest: %v", err)
	}

	t.Setenv("GITHUB_RUN_ATTEMPT", "4")
	t.Setenv("GITHUB_OUTPUT", retryOutput)

	err = executeWorkerCommand(t, dependencies, "scan", "discover", "--work-dir", retry, "--run-attempt", "2", "--manifest-input", manifestPath)
	if err != nil {
		t.Fatalf("reuse original manifest: %v", err)
	}

	retryPath := filepath.Join(retry, "discovery", "manifest.json")

	reusedManifest, err := os.ReadFile(retryPath)
	if err != nil || client.calls != 1 || !bytes.Equal(manifest, reusedManifest) {
		t.Fatalf("manifest reuse = %t, API calls = %d, err = %v", bytes.Equal(manifest, reusedManifest), client.calls, err)
	}

	err = executeWorkerCommand(t, dependencies, "scan", "normalize", "--work-dir", retry,
		"--batch-id", "batch-0001", "--request-id", "req-scan", "--step-outcome", "failure")
	if err != nil {
		t.Fatalf("normalize missing batch result: %v", err)
	}

	legacyOutput := filepath.Join(retry, "legacy-envelope.json")

	err = executeWorkerCommand(t, dependencies, "scan", "--normalize", "--manifest", retryPath,
		"--batch-id", "batch-0001", "--request-id", "req-scan", "--step-outcome", "failure",
		"--run-id", "100", "--run-attempt", "4", "--run-repository", "clwsgruk/snapforge",
		"--input", filepath.Join(retry, "missing.json"), "--output", legacyOutput,
		"--detail-output", filepath.Join(retry, "legacy-detail.json"))
	if err != nil {
		t.Fatalf("normalize missing batch result via legacy command: %v", err)
	}

	legacyEnvelope, err := os.ReadFile(legacyOutput)
	if err != nil {
		t.Fatalf("read legacy envelope: %v", err)
	}

	batchEnvelope, err := os.ReadFile(filepath.Join(retry, "envelope.json"))
	if err != nil || !bytes.Equal(batchEnvelope, legacyEnvelope) {
		t.Fatalf("new normalization matches legacy = %t, err = %v", bytes.Equal(batchEnvelope, legacyEnvelope), err)
	}

	batch, err := operation.Decode(batchEnvelope)
	if err != nil || batch.Run.Attempt != 4 || batch.RequestID != "req-scan" {
		t.Fatalf("batch uses current attempt and shared request ID = %+v, err = %v", batch, err)
	}

	err = executeWorkerCommand(t, dependencies, "scan", "reconcile", "--work-dir", retry, "--request-id", "req-scan")
	if err != nil {
		t.Fatalf("reconcile incomplete coverage: %v", err)
	}

	coverageEnvelope, err := os.ReadFile(filepath.Join(retry, "reconcile", "envelope.json"))
	if err != nil {
		t.Fatalf("read coverage envelope: %v", err)
	}

	coverage, err := operation.Decode(coverageEnvelope)
	if err != nil || coverage.Run.Attempt != 4 || coverage.Outcome != operation.OutcomeScanIncomplete {
		t.Fatalf("coverage run and outcome = %+v, err = %v", coverage, err)
	}

	outputs, err := os.ReadFile(retryOutput)
	if err != nil || !strings.Contains(string(outputs), "manifest-attempt=2\n") ||
		!strings.Contains(string(outputs), "event-id="+batch.EventID+"\n") ||
		!strings.Contains(string(outputs), "event-id="+coverage.EventID+"\n") {
		t.Fatalf("retry GitHub outputs = %q, err = %v", outputs, err)
	}
}

func TestReconcileCommandWritesCoverageAndRoutes(t *testing.T) {
	manifest, err := collection.NewManifest(collection.DiscoverRequest{ScanID: "scan-100", FetchedAt: time.Now()},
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
	envelopePath := filepath.Join(directory, "envelope.json")
	routesPath := filepath.Join(directory, "routes.json")

	err = executeWorkerCommand(t, testWorkerDependencies(nil, nil), "reconcile", "--scan-id=scan-100",
		"--run-id=100", "--run-repository=clwsgruk/snapforge", "--request-id=req-scan", "--manifest="+manifestPath, "--discovery-failure="+filepath.Join(directory, "missing-failure.json"),
		"--results="+filepath.Join(directory, "missing-results"), "--coverage-output="+coveragePath,
		"--envelope-output="+envelopePath, "--routes-output="+routesPath)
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

	envelopeData, err := os.ReadFile(envelopePath)
	if err != nil {
		t.Fatalf("read coverage envelope: %v", err)
	}

	envelope, err := operation.Decode(envelopeData)
	if err != nil || envelope.Outcome != operation.OutcomeScanIncomplete || envelope.Scan == nil || len(envelope.Scan.Batches) != 1 ||
		len(envelope.Scan.Batches[0].ReturnedRepositories) != 0 || envelope.RequestID != "req-scan" {
		t.Fatalf("unexpected coverage envelope: %#v, %v", envelope, err)
	}

	routesData, err := os.ReadFile(routesPath)
	if err != nil {
		t.Fatalf("read routes: %v", err)
	}

	if _, err := collection.DecodeRoutes(routesData); err != nil {
		t.Fatalf("decode routes: %v", err)
	}
}

func TestReconcileCommandWritesWorkerErrorOnInternalFailure(t *testing.T) {
	for _, test := range []struct {
		name       string
		manifestID string
		zeroTime   bool
	}{
		{name: "reconcile error", manifestID: "scan-other"},
		{name: "coverage envelope error", manifestID: "scan-100", zeroTime: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			manifest, err := collection.NewManifest(collection.DiscoverRequest{ScanID: test.manifestID, FetchedAt: time.Now()},
				collection.DefaultTokenatorRepository, collection.DefaultTokenatorPath,
				[]byte("org: snapcrafters\nrepos:\n  - name: example\n"))
			if err != nil {
				t.Fatalf("build failure manifest: %v", err)
			}

			manifestData, err := manifest.Encode()
			if err != nil {
				t.Fatalf("encode failure manifest: %v", err)
			}

			directory := t.TempDir()

			manifestPath := filepath.Join(directory, "manifest.json")
			if err := os.WriteFile(manifestPath, manifestData, 0o600); err != nil {
				t.Fatalf("write failure manifest: %v", err)
			}

			dependencies := testWorkerDependencies(nil, nil)
			if test.zeroTime {
				dependencies.now = func() time.Time { return time.Time{} }
			}

			envelopePath := filepath.Join(directory, "envelope.json")
			coveragePath := filepath.Join(directory, "coverage.json")
			routesPath := filepath.Join(directory, "routes.json")

			err = executeWorkerCommand(t, dependencies, "reconcile", "--scan-id=scan-100", "--run-id=100", "--run-repository=clwsgruk/snapforge",
				"--manifest="+manifestPath, "--discovery-failure="+filepath.Join(directory, "missing-failure.json"),
				"--results="+filepath.Join(directory, "missing-results"), "--coverage-output="+coveragePath,
				"--envelope-output="+envelopePath, "--routes-output="+routesPath)
			if err != nil {
				t.Fatalf("reconcile internal failure escaped normalization: %v", err)
			}

			data, err := os.ReadFile(envelopePath)
			if err != nil {
				t.Fatalf("read worker-error envelope: %v", err)
			}

			envelope, err := operation.Decode(data)
			if err != nil || envelope.Outcome != operation.OutcomeWorkerError || envelope.Status != operation.StatusFailed || envelope.Scan != nil {
				t.Fatalf("unexpected normalized failure envelope: %#v, %v", envelope, err)
			}

			routesData, err := os.ReadFile(routesPath)
			if err != nil {
				t.Fatalf("read fallback routes: %v", err)
			}

			if _, err := collection.DecodeRoutes(routesData); err != nil {
				t.Fatalf("decode fallback routes: %v", err)
			}
		})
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
