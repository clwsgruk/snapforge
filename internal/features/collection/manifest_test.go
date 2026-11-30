package collection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"hegel.dev/go/hegel"
)

var manifestRepositoryNames = hegel.FromRegex(`[a-z][a-z0-9-]{0,15}`, true)

func drawManifest(ht *hegel.T) Manifest {
	names := hegel.Draw(ht, hegel.UniqueLists(manifestRepositoryNames).MinSize(1).MaxSize(24))
	slices.Sort(names)

	var inventory strings.Builder
	inventory.WriteString("org: snapcrafters\nrepos:\n")

	for _, name := range names {
		fmt.Fprintf(&inventory, "  - name: %s\n", name)
	}

	manifest, err := NewManifest(DiscoverRequest{
		ScanID:    "scan-" + hegel.Draw(ht, hegel.FromRegex(`[0-9]{1,12}`, true)),
		BatchSize: hegel.Draw(ht, hegel.Integers(1, 8)),
		FetchedAt: time.Unix(hegel.Draw(ht, hegel.Integers[int64](1_700_000_000, 1_900_000_000)), 0),
	}, "snapcrafters/tokenator", "tokenator.yaml", []byte(inventory.String()))
	if err != nil {
		ht.Fatalf("build manifest: %v", err)
	}

	return manifest
}

func requireManifestEqual(t *hegel.T, got, want Manifest) {
	if got.SchemaVersion != want.SchemaVersion || got.ScanID != want.ScanID || got.Inventory != want.Inventory ||
		!slices.EqualFunc(got.Batches, want.Batches, func(left, right Batch) bool {
			return left.ID == right.ID && slices.Equal(left.Repositories, right.Repositories)
		}) {
		t.Fatalf("manifest round trip changed it:\ngot  %#v\nwant %#v", got, want)
	}
}

func TestManifestRoundTripAndCoverage(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		manifest := drawManifest(ht)

		data, err := manifest.Encode()
		if err != nil {
			ht.Fatalf("encode manifest: %v", err)
		}

		decoded, err := DecodeManifest(data)
		if err != nil {
			ht.Fatalf("decode manifest: %v", err)
		}

		requireManifestEqual(ht, decoded, manifest)

		reencoded, err := decoded.Encode()
		if err != nil {
			ht.Fatalf("re-encode manifest: %v", err)
		}

		if !bytes.Equal(data, reencoded) {
			ht.Fatal("manifest encoding is not deterministic")
		}

		covered := decoded.Repositories()
		if !slices.IsSorted(covered) || len(covered) == 0 {
			ht.Fatalf("coverage is empty or unsorted: %v", covered)
		}

		seen := make(map[string]bool)

		for _, batch := range decoded.Batches {
			selected, err := decoded.Batch(batch.ID)
			if err != nil {
				ht.Fatalf("select %s: %v", batch.ID, err)
			}

			if !slices.Equal(selected.Repositories, batch.Repositories) {
				ht.Fatalf("selected batch %s differs", batch.ID)
			}

			for _, repository := range selected.Repositories {
				if seen[repository] {
					ht.Fatalf("repository %s occurs twice", repository)
				}

				seen[repository] = true
			}
		}

		if len(seen) != len(covered) {
			ht.Fatalf("covered %d unique repositories, want %d", len(seen), len(covered))
		}
	})
}

func TestDecodeManifestRejectsBoundFieldMutations(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		manifest := drawManifest(ht)
		mutation := hegel.Draw(ht, hegel.Integers(0, 7))

		switch mutation {
		case 0:
			manifest.SchemaVersion += "-changed"
		case 1:
			manifest.ScanID = "not a scan ID"
		case 2:
			manifest.Inventory.Digest = "sha256:not-a-digest"
		case 3:
			manifest.Inventory.URL = "https://example.invalid/inventory"
		case 4:
			manifest.Batches[0].Repositories = append(manifest.Batches[0].Repositories, manifest.Batches[0].Repositories[0])
		case 5:
			manifest.Batches = nil
		case 6:
			manifest.Batches[0].ID = "batch-other"
		case 7:
			manifest.Inventory.FetchedAt = time.Time{}
		}

		data, err := json.Marshal(manifest)
		if err != nil {
			ht.Fatalf("marshal mutation: %v", err)
		}

		if _, err := DecodeManifest(data); !errors.Is(err, ErrInvalidManifest) {
			ht.Fatalf("mutation %d was accepted: %v", mutation, err)
		}
	})
}

type inventoryReaderFunc func(context.Context, string, string, string) ([]byte, error)

func (f inventoryReaderFunc) RawContents(ctx context.Context, repository, path, ref string) ([]byte, error) {
	return f(ctx, repository, path, ref)
}

func TestDiscoverUsesDefaultBranchOnce(t *testing.T) {
	calls := 0
	reader := inventoryReaderFunc(func(_ context.Context, repository, path, ref string) ([]byte, error) {
		calls++

		if repository != "snapcrafters/tokenator" || path != "tokenator.yaml" || ref != "HEAD" {
			t.Fatalf("unexpected inventory request: %s %s %s", repository, path, ref)
		}

		return []byte("org: snapcrafters\nrepos:\n  - name: example\n"), nil
	})

	manifest, err := Discover(t.Context(), reader, DiscoverRequest{ScanID: "scan-1", FetchedAt: time.Now()})
	if err != nil {
		t.Fatalf("discover inventory: %v", err)
	}

	if calls != 1 || len(manifest.Batches) != 1 || manifest.Inventory.Digest == "" {
		t.Fatalf("unexpected discovery: calls=%d manifest=%#v", calls, manifest)
	}
}
