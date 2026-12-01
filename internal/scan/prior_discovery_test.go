package scan

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"hegel.dev/go/hegel"
)

var errUnavailableArtifactList = errors.New("metadata unavailable")

type artifactLookupFunc func(context.Context, string, any) error

func (f artifactLookupFunc) Get(ctx context.Context, path string, output any) error {
	return f(ctx, path, output)
}

func TestPriorDiscoveryMatchesCanonicalEarlierAttempt(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		attempt := hegel.Draw(ht, hegel.Integers[int](-500_000, 500_000))
		current := hegel.Draw(ht, hegel.Integers[int](1, 500_000))
		raw := strconv.Itoa(attempt)
		p := PriorDiscovery{Run: operation.Run{Repository: "clwsgruk/snapforge", ID: 42, Attempt: current}}

		got, kind := p.priorArtifact("monitor-42-attempt-" + raw + "-discovery")
		if attempt >= 1 && attempt < current {
			if got != attempt || kind != "discovery" {
				ht.Fatalf("prior artifact = %d %q, want %d discovery", got, kind, attempt)
			}

			return
		}

		if got != 0 || kind != "" {
			ht.Fatalf("non-prior artifact accepted: %d %q", got, kind)
		}
	})
}

func TestPriorDiscoverySelectsNewestEarlierManifest(t *testing.T) {
	p := testPriorDiscovery(t, 12)
	writePriorArtifact(t, p, 1, "manifest.json", []byte("original"))
	want := writePriorArtifact(t, p, 10, "manifest.json", []byte("latest"))
	writePriorArtifact(t, p, 11, "discovery-failure.json", validPriorFailure(t))
	writePriorArtifact(t, p, 12, "manifest.json", []byte("current attempt"))

	path, attempt, err := p.Select(t.Context(), func() (ArtifactLookup, error) {
		t.Fatal("manifest selection called the run metadata API")

		return nil, nil
	})
	if err != nil || path != want || attempt != 10 {
		t.Fatalf("select = %q, attempt %d, error %v", path, attempt, err)
	}
}

func TestPriorDiscoveryBlocksOnUncertainDownloads(t *testing.T) {
	for _, test := range []struct {
		name    string
		outcome operation.StepOutcome
		file    string
	}{
		{name: "failed after a partial download", outcome: operation.StepFailure, file: "manifest.json"},
		{name: "cancelled download", outcome: operation.StepCancelled, file: "manifest.json"},
		{name: "successful but missing both files", outcome: operation.StepSuccess, file: "unexpected.json"},
		{name: "successful but invalid failure artifact", outcome: operation.StepSuccess, file: "discovery-failure.json"},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := testPriorDiscovery(t, 3)
			p.DownloadOutcome = test.outcome
			writePriorArtifact(t, p, 1, "manifest.json", []byte("older"))
			writePriorArtifact(t, p, 2, test.file, []byte("downloaded bytes"))

			path, attempt, err := p.Select(t.Context(), func() (ArtifactLookup, error) {
				t.Fatal("uncertain download unexpectedly called the run metadata API")

				return nil, nil
			})
			if !errors.Is(err, errPriorDiscovery) || path != "" || attempt != 0 {
				t.Fatalf("select = %q, attempt %d, error %v", path, attempt, err)
			}
		})
	}
}

func TestPriorDiscoveryVerifiesTheAbsenceOfManifest(t *testing.T) {
	for _, test := range []struct {
		name      string
		failure   bool
		extraName string
		apiError  error
		wantFresh bool
	}{
		{name: "no previous artifacts", wantFresh: true},
		{name: "failure artifact alone", failure: true, wantFresh: true},
		{name: "missing known discovery artifact", extraName: "monitor-42-attempt-2-discovery"},
		{name: "prior batch with missing discovery", extraName: "monitor-42-attempt-2-batch-batch-0001"},
		{name: "metadata lookup fails", apiError: errUnavailableArtifactList},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := testPriorDiscovery(t, 3)
			artifacts := []runArtifact{}

			if test.failure {
				writePriorArtifact(t, p, 1, "discovery-failure.json", validPriorFailure(t))

				artifacts = append(artifacts, runArtifact{ID: 1, Name: "monitor-42-attempt-1-discovery"})
			}

			if test.extraName != "" {
				artifacts = append(artifacts, runArtifact{ID: 2, Name: test.extraName})
			}

			path, attempt, err := p.Select(t.Context(), func() (ArtifactLookup, error) {
				return artifactLookupFunc(func(_ context.Context, path string, output any) error {
					const wantPath = "repos/clwsgruk/snapforge/actions/runs/42/artifacts?per_page=100&page=1"
					if path != wantPath {
						t.Errorf("lookup run artifacts at %q, want %q", path, wantPath)
					}

					total := len(artifacts)
					*output.(*artifactPage) = artifactPage{Total: &total, Artifacts: artifacts}

					return test.apiError
				}), nil
			})
			if path != "" || (test.wantFresh && (err != nil || attempt != 3)) ||
				(!test.wantFresh && (!errors.Is(err, errPriorDiscovery) || attempt != 0)) {
				t.Fatalf("select = %q, attempt %d, error %v, want fresh = %t", path, attempt, err, test.wantFresh)
			}
		})
	}
}

func testPriorDiscovery(t *testing.T, attempt int) PriorDiscovery {
	t.Helper()

	return PriorDiscovery{
		Directory: t.TempDir(), DownloadOutcome: operation.StepSuccess,
		Run: operation.Run{Repository: "clwsgruk/snapforge", ID: 42, Attempt: attempt},
	}
}

func writePriorArtifact(t *testing.T, p PriorDiscovery, attempt int, name string, data []byte) string {
	t.Helper()

	path := filepath.Join(p.Directory, fmt.Sprintf("monitor-%d-attempt-%d-discovery", p.Run.ID, attempt), name)

	if err := workerprocess.WriteFile(path, data); err != nil {
		t.Fatalf("write downloaded artifact: %v", err)
	}

	return path
}

func validPriorFailure(t *testing.T) []byte {
	t.Helper()

	failure := NewDiscoveryFailure("scan-42", DefaultTokenatorRepository, DefaultTokenatorPath, time.Unix(1, 0))

	data, err := failure.Encode()
	if err != nil {
		t.Fatalf("encode discovery failure fixture: %v", err)
	}

	return data
}

func TestPriorDiscoveryDoesNotRelyOnChangingArtifactInventory(t *testing.T) {
	p := testPriorDiscovery(t, 3)

	first := make([]runArtifact, artifactPageSize)
	for i := range first {
		first[i] = runArtifact{ID: int64(i + 1), Name: fmt.Sprintf("unrelated-%d", i)}
	}

	pages := 0

	_, _, err := p.Select(t.Context(), func() (ArtifactLookup, error) {
		return artifactLookupFunc(func(_ context.Context, _ string, output any) error {
			pages++

			total := artifactPageSize + 1

			page := artifactPage{Total: &total, Artifacts: first}
			if pages > 1 {
				total--
				page.Artifacts = []runArtifact{}
			}

			*output.(*artifactPage) = page

			return nil
		}), nil
	})
	if !errors.Is(err, errPriorDiscovery) || pages != 2 {
		t.Fatalf("prior discoveries needed %d metadata pages, error = %v", pages, err)
	}
}
