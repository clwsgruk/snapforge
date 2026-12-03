package main

import (
	"context"
	"crypto/sha256"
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

func TestSingleJobScanReusesPinAndKeepsCompleteSiblings(t *testing.T) {
	const repositories = 11

	var inventory strings.Builder
	inventory.WriteString("org: snapcrafters\nrepos:\n")

	for index := range repositories {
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
		len(first.ScanResult.ExpectedRepositories) != repositories ||
		len(first.ScanResult.Repositories) != repositories {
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

	restore := testWorkerDependencies(&monitorCLIReader{}, nil)
	runScanCommand(t, restore, "pin", "--work-dir", retry, "--inventory-input", filepath.Join(original, "discovery", "inventory.json"))

	second, _ := observeTestScan(t, dependencies, retry, "success")
	if second.Outcome != operation.OutcomeCompleted || second.EventID == first.EventID || second.OperationID != first.OperationID ||
		!slices.Equal(second.ScanResult.ExpectedRepositories, first.ScanResult.ExpectedRepositories) ||
		second.ScanResult.Inventory != first.ScanResult.Inventory || client.calls != 1 {
		t.Fatalf("rerun changed the pin or reused event identity, run = %+v, fetches = %d", second, client.calls)
	}
}

func TestSingleJobScanReportsUnavailableWhenPinClientFails(t *testing.T) {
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
