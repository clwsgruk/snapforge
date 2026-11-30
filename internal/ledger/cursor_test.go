package ledger

import (
	"strings"
	"testing"

	"hegel.dev/go/hegel"
)

func TestProducerIDsNeverMapToReservedPaths(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		id := hegel.Draw(ht, hegel.SampledFrom([]string{"publication-cursor", "dashboard.json", "cursor", "publication", "finding-1", "scan-42"}))
		finding := "finding-" + id

		paths := []string{operationPath(id), scanPath(id), scanBatchPath(id, "batch-1")}
		if path, err := findingPath(finding); err == nil {
			paths = append(paths, path)
		}

		for _, path := range paths {
			if path == publicationCursorPath || path == DashboardPath || strings.HasPrefix(path, "publication/") || strings.HasPrefix(path, "audit/index/") {
				ht.Fatalf("producer id %q maps to reserved path %q", id, path)
			}
		}
	})
}
