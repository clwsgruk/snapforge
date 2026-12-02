package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/scan"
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

func TestScanNormalizeFailureNeedsNoGitHubToken(t *testing.T) {
	manifest, err := scan.NewManifest(scan.DiscoverRequest{ScanID: "scan-100", FetchedAt: time.Now()},
		scan.DefaultTokenatorRepository, scan.DefaultTokenatorPath,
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

	outputs, err := os.ReadFile(originalOutput)
	if err != nil || !strings.Contains(string(outputs), "manifest-attempt=2\n") {
		t.Fatalf("original discovery outputs = %q, err = %v", outputs, err)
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

	batch := checkRetryBatchNormalization(t, dependencies, retry, retryPath)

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

	outputs, err = os.ReadFile(retryOutput)
	if err != nil || !strings.Contains(string(outputs), "manifest-attempt=2\n") ||
		!strings.Contains(string(outputs), "event-id="+batch.EventID+"\n") ||
		!strings.Contains(string(outputs), "event-id="+coverage.EventID+"\n") {
		t.Fatalf("retry GitHub outputs = %q, err = %v", outputs, err)
	}
}

func checkRetryBatchNormalization(t *testing.T, dependencies workerDependencies, retry, retryPath string) operation.Envelope {
	t.Helper()

	err := executeWorkerCommand(t, dependencies, "scan", "normalize", "--work-dir", retry,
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

	return batch
}

func TestReconcileCommandWritesCoverage(t *testing.T) {
	manifest, err := scan.NewManifest(scan.DiscoverRequest{ScanID: "scan-100", FetchedAt: time.Now()},
		scan.DefaultTokenatorRepository, scan.DefaultTokenatorPath,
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

	err = executeWorkerCommand(t, testWorkerDependencies(nil, nil), "reconcile", "--scan-id=scan-100",
		"--run-id=100", "--run-repository=clwsgruk/snapforge", "--request-id=req-scan", "--manifest="+manifestPath, "--discovery-failure="+filepath.Join(directory, "missing-failure.json"),
		"--results="+filepath.Join(directory, "missing-results"), "--coverage-output="+coveragePath,
		"--envelope-output="+envelopePath)
	if err != nil {
		t.Fatalf("reconcile command: %v", err)
	}

	coverageData, err := os.ReadFile(coveragePath)
	if err != nil {
		t.Fatalf("read coverage: %v", err)
	}

	var coverage scan.Coverage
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
			manifest, err := scan.NewManifest(scan.DiscoverRequest{ScanID: test.manifestID, FetchedAt: time.Now()},
				scan.DefaultTokenatorRepository, scan.DefaultTokenatorPath,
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

			err = executeWorkerCommand(t, dependencies, "reconcile", "--scan-id=scan-100", "--run-id=100", "--run-repository=clwsgruk/snapforge",
				"--manifest="+manifestPath, "--discovery-failure="+filepath.Join(directory, "missing-failure.json"),
				"--results="+filepath.Join(directory, "missing-results"), "--coverage-output="+coveragePath,
				"--envelope-output="+envelopePath)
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
		})
	}
}

const monitorRequestCount = "GitHub REST requests sent by monitor worker: 0\n"

func captureWorkerStderr(t *testing.T, dependencies workerDependencies, args ...string) (string, error) {
	t.Helper()

	var stderr bytes.Buffer

	command := newRootCommandWithDependencies(dependencies)
	command.SetArgs(args)
	command.SetOut(io.Discard)
	command.SetErr(&stderr)

	err := command.ExecuteContext(t.Context())
	if err != nil {
		reportError(&stderr, err)
	}

	return stderr.String(), err
}

func writeScanManifest(t *testing.T, path, scanID string) []byte {
	t.Helper()

	manifest, err := scan.NewManifest(scan.DiscoverRequest{
		ScanID: scanID, FetchedAt: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC),
	}, scan.DefaultTokenatorRepository, scan.DefaultTokenatorPath, []byte("org: snapcrafters\nrepos:\n  - name: example\n"))
	if err != nil {
		t.Fatalf("build manifest: %v", err)
	}

	data, err := manifest.Encode()
	if err != nil {
		t.Fatalf("encode manifest: %v", err)
	}

	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	return data
}

type archivedScanGitHub struct {
	fakeWorkerGitHub
}

func (archivedScanGitHub) Get(_ context.Context, _ string, target any) error {
	return json.Unmarshal([]byte(`{"archived":true}`), target)
}

func TestCollectQuietPreservesArtifactsAndErrors(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
	}{
		{name: "grouped", args: []string{"scan", "collect"}},
		{name: "legacy", args: []string{"scan"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("GITHUB_REPOSITORY", "clwsgruk/snapforge")
			t.Setenv("GITHUB_RUN_ID", "100")
			t.Setenv("GITHUB_RUN_ATTEMPT", "4")

			directory := t.TempDir()
			manifestPath := filepath.Join(directory, "manifest.json")
			writeScanManifest(t, manifestPath, "scan-100")

			envelopePath := filepath.Join(directory, "envelope.json")
			detailPath := filepath.Join(directory, "detail.json")
			args := slices.Clone(test.args)
			args = append(args, "--manifest="+manifestPath, "--batch-id=batch-0001",
				"--output="+envelopePath, "--detail-output="+detailPath)
			dependencies := testWorkerDependencies(&archivedScanGitHub{}, nil)

			stderr, err := captureWorkerStderr(t, dependencies, args...)
			if err != nil || stderr != monitorRequestCount {
				t.Fatalf("default collect stderr = %q, err = %v", stderr, err)
			}

			checkCollectedArtifacts(t, envelopePath, detailPath)

			if err := errors.Join(os.Remove(envelopePath), os.Remove(detailPath)); err != nil {
				t.Fatalf("remove artifacts from default collect: %v", err)
			}

			args = append(args, "--quiet")

			stderr, err = captureWorkerStderr(t, dependencies, args...)
			if err != nil || stderr != "" {
				t.Fatalf("quiet collect stderr = %q, err = %v", stderr, err)
			}

			checkCollectedArtifacts(t, envelopePath, detailPath)

			stderr, err = captureWorkerStderr(t, testWorkerDependencies(nil, io.ErrUnexpectedEOF), args...)
			if !errors.Is(err, io.ErrUnexpectedEOF) || !strings.Contains(stderr, "initialise GitHub client") || strings.Contains(stderr, "REST requests") {
				t.Fatalf("quiet collect failure stderr = %q, err = %v", stderr, err)
			}
		})
	}
}

func checkCollectedArtifacts(t *testing.T, envelopePath, detailPath string) {
	t.Helper()

	data, err := os.ReadFile(envelopePath)
	if err != nil {
		t.Fatalf("read collected envelope: %v", err)
	}

	envelope, err := operation.Decode(data)
	if err != nil || envelope.ScanBatch == nil || envelope.ScanBatch.BatchID != "batch-0001" || envelope.ScanBatch.RunAttempt != 4 {
		t.Fatalf("collected envelope batch = %+v, err = %v", envelope.ScanBatch, err)
	}

	data, err = os.ReadFile(detailPath)
	if err != nil {
		t.Fatalf("read collected batch detail: %v", err)
	}

	detail, err := scan.DecodeBatchResult(data)
	if err != nil || detail.BatchID != envelope.ScanBatch.BatchID || !detail.Complete() {
		t.Fatalf("collected batch detail = %+v, err = %v", detail, err)
	}
}

func TestSingleJobScanReusesPinAndKeepsCompleteSiblings(t *testing.T) {
	var inventory strings.Builder
	inventory.WriteString("org: snapcrafters\nrepos:\n")

	for index := range scan.MaxBatchRepositories + 1 {
		fmt.Fprintf(&inventory, "  - name: repo-%02d\n", index)
	}

	client := &partialScanGitHub{fakeWorkerGitHub: fakeWorkerGitHub{inventory: inventory.String()}, failFirst: true}
	dependencies := testWorkerDependencies(client, nil)

	t.Setenv("GITHUB_REPOSITORY", "clwsgruk/snapforge")
	t.Setenv("GITHUB_RUN_ID", "100")
	t.Setenv("GITHUB_OUTPUT", filepath.Join(t.TempDir(), "output"))
	t.Setenv("GITHUB_RUN_ATTEMPT", "1")
	original := t.TempDir()

	runScanCommand(t, dependencies, "pin", "--work-dir", original)

	first, raw := observeTestScan(t, dependencies, original, "success")
	if first.Outcome != operation.OutcomeScanIncomplete ||
		len(first.ScanResult.ExpectedRepositories) != scan.MaxBatchRepositories+1 ||
		len(first.ScanResult.Repositories) != scan.MaxBatchRepositories+1 {
		t.Fatalf("unexpected coverage %+v", first)
	}

	for index, ref := range first.ScanResult.Repositories {
		member, err := os.ReadFile(filepath.Join(original, "scan", ref.Path()))
		if err != nil {
			t.Fatal(err)
		}

		result, err := operation.DecodeScanRepository(member, ref)
		if err != nil || result.Complete != (index != 0) {
			t.Fatalf("repository %d result = %+v, err = %v", index, result, err)
		}

		if _, err := operation.DecodeScanRepository(append(member, ' '), ref); err == nil {
			t.Fatalf("repository %d accepted changed bytes", index)
		}
	}

	digest := fmt.Sprintf("payload-digest=sha256:%x\n", sha256.Sum256(raw))

	output, err := os.ReadFile(os.Getenv("GITHUB_OUTPUT"))
	if err != nil || !strings.Contains(string(output), digest) {
		t.Fatalf("payload digest output = %q, err = %v", output, err)
	}

	t.Setenv("GITHUB_RUN_ATTEMPT", "2")
	retry := t.TempDir()
	client.inventory = "org: snapcrafters\nrepos:\n  - name: changed\n"
	client.failFirst = false

	runScanCommand(t, dependencies, "pin", "--work-dir", retry, "--inventory-input", filepath.Join(original, "discovery", "inventory.json"))

	second, _ := observeTestScan(t, dependencies, retry, "success")
	if second.Outcome != operation.OutcomeCompleted || second.EventID == first.EventID || second.OperationID != first.OperationID ||
		!slices.Equal(second.ScanResult.ExpectedRepositories, first.ScanResult.ExpectedRepositories) ||
		second.ScanResult.Inventory != first.ScanResult.Inventory || client.calls != 1 {
		t.Fatalf("rerun changed the pin or reused event identity, run = %+v, fetches = %d", second, client.calls)
	}
}

func TestSingleJobScanMissingPinNeedsNoGitHubAccess(t *testing.T) {
	dependencies := testWorkerDependencies(nil, io.ErrUnexpectedEOF)

	t.Setenv("GITHUB_REPOSITORY", "clwsgruk/snapforge")
	t.Setenv("GITHUB_RUN_ID", "100")
	t.Setenv("GITHUB_RUN_ATTEMPT", "2")
	t.Setenv("GITHUB_OUTPUT", filepath.Join(t.TempDir(), "output"))
	dir := t.TempDir()

	err := executeWorkerCommand(t, dependencies, "scan", "pin", "--work-dir", dir)
	if !errors.Is(err, scan.ErrInvalidInventory) {
		t.Fatalf("rerun without a pin = %v", err)
	}

	result, _ := observeTestScan(t, dependencies, dir, "failure")
	if result.Outcome != operation.OutcomeInventoryUnavailable || result.ScanResult.CoverageComplete() || result.Reason == "" {
		t.Fatalf("missing pin result = %+v", result)
	}
}

type partialScanGitHub struct {
	fakeWorkerGitHub
	failFirst bool
}

func (g *partialScanGitHub) Get(_ context.Context, path string, _ any) error {
	if g.failFirst && path == "repos/snapcrafters/repo-00" {
		return io.ErrUnexpectedEOF
	}

	return nil
}

func runScanCommand(t *testing.T, dependencies workerDependencies, args ...string) {
	t.Helper()

	if err := executeWorkerCommand(t, dependencies, append([]string{"scan"}, args...)...); err != nil {
		t.Fatal(err)
	}
}

func observeTestScan(t *testing.T, dependencies workerDependencies, dir, pinOutcome string) (operation.Envelope, []byte) {
	t.Helper()

	runScanCommand(t, dependencies, "observe", "--work-dir", dir, "--pin-outcome", pinOutcome)

	data, err := os.ReadFile(filepath.Join(dir, "scan", "envelope.json"))
	if err != nil {
		t.Fatal(err)
	}

	result, err := operation.Decode(data)
	if err != nil || result.ScanResult == nil {
		t.Fatalf("scan envelope = %+v, err = %v", result, err)
	}

	return result, data
}
