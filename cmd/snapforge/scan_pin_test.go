package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/scan"
)

type scanPinReader struct {
	monitorCLIReader
	unsigned   bool
	readStatus int
	reads      []string
}

func (r *scanPinReader) Get(ctx context.Context, path string, target any) error {
	if r.unsigned && strings.Contains(path, "/commits/") {
		return json.Unmarshal([]byte(`{"sha":"`+monitorFixtureSHA+`","commit":{"verification":{"verified":false}}}`), target)
	}

	return r.monitorCLIReader.Get(ctx, path, target)
}

func (r *scanPinReader) RawContents(ctx context.Context, repo, path, sha string) ([]byte, error) {
	r.reads = append(r.reads, repo+"/"+path+"@"+sha)
	if r.readStatus != 0 {
		return nil, &api.HTTPError{StatusCode: r.readStatus}
	}

	return r.monitorCLIReader.RawContents(ctx, repo, path, sha)
}

func scanPinFixture(t *testing.T, runID int64, source string) []byte {
	t.Helper()

	pin := databranch.ScanInventoryPin{
		RunID: runID, Repositories: []string{"snapcrafters/example"},
		Inventory: operation.ScanInventory{
			Source: scan.DefaultInventorySource, FetchedAt: time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC),
			Digest: operation.PayloadDigest([]byte(source)),
		},
	}

	data, err := databranch.EncodeRecord(pin)
	if err != nil {
		t.Fatal(err)
	}

	return data
}

func TestScanRerunUsesOnlyVerifiedPinOrOriginalUpload(t *testing.T) {
	published := scanPinFixture(t, 42, "Tokenator original")
	substitute := scanPinFixture(t, 42, "different Tokenator source")
	swapped := scanPinFixture(t, 43, "another run")
	t.Setenv("GITHUB_REPOSITORY", directScanRepository)
	t.Setenv("GITHUB_RUN_ID", "42")
	t.Setenv("GITHUB_RUN_ATTEMPT", "3")

	for _, tc := range []struct {
		name                      string
		committed, artifact, want []byte
		unsigned, missing         bool
		status                    int
	}{
		{name: "signed pin after upload expired", committed: published, want: published},
		{name: "signed digest takes precedence over substitution", committed: published, artifact: substitute, want: published},
		{name: "signed absence permits original upload", artifact: published, want: published},
		{name: "signed absence requests original upload", missing: true},
		{name: "sibling run pin", committed: swapped, artifact: published},
		{name: "sibling run upload", artifact: swapped},
		{name: "malformed signed pin", committed: []byte("{}"), artifact: published},
		{name: "untrusted head", unsigned: true, artifact: published},
		{name: "signed record denied", status: http.StatusForbidden, artifact: published},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := &scanPinReader{unsigned: tc.unsigned, readStatus: tc.status}
			path := databranch.ScanInventoryPath(42)
			reader.files = map[string][]byte{path: tc.committed}
			dir := t.TempDir()
			output := filepath.Join(dir, "outputs")
			t.Setenv("GITHUB_OUTPUT", output)

			args := []string{"scan", "pin", "--work-dir", dir}
			if tc.artifact != nil {
				file := filepath.Join(dir, "from-actions.json")
				if err := os.WriteFile(file, tc.artifact, 0o600); err != nil {
					t.Fatal(err)
				}

				args = append(args, "--inventory-input", file)
			}

			err := executeWorkerCommand(t, testWorkerDependencies(reader, nil), args...)
			if (err == nil) != (tc.want != nil) || errors.Is(err, scan.ErrInventoryNotPublished) != tc.missing {
				t.Fatalf("pin error = %v", err)
			}

			data, err := os.ReadFile(filepath.Join(dir, "discovery", "inventory.json"))
			if string(data) != string(tc.want) || (tc.want == nil && !errors.Is(err, os.ErrNotExist)) {
				t.Fatalf("wrong inventory %s, error %v", data, err)
			}

			flags, _ := os.ReadFile(output)
			if strings.Contains(string(flags), "inventory-missing=true") != tc.missing {
				t.Fatalf("incorrect Actions download signal: %q", flags)
			}

			if tc.unsigned && len(reader.reads) != 0 || !tc.unsigned && (len(reader.reads) != 1 || reader.reads[0] != directScanRepository+"/"+path+"@"+monitorFixtureSHA) {
				t.Fatalf("unexpected inventory reads: %v", reader.reads)
			}
		})
	}
}

const directScanRepository = "clwsgruk/snapforge"
