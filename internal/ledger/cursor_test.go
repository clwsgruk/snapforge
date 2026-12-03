package ledger

import (
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/databranch"
)

func TestProducerIDsNeverMapToReservedPaths(t *testing.T) {
	t.Parallel()

	for _, id := range []string{"publication-cursor", "dashboard.json", "cursor", "publication", "finding-1", "scan-42"} {
		finding := "finding-" + id

		paths := []string{databranch.OperationPath(id), scanPath(id), scanBatchPath(id, "batch-1")}
		if path, err := findingPath(finding); err == nil {
			paths = append(paths, path)
		}

		for _, path := range paths {
			if path == publicationCursorPath || path == databranch.DashboardPath || strings.HasPrefix(path, "publication/") || strings.HasPrefix(path, "events/") {
				t.Fatalf("producer id %q maps to reserved path %q", id, path)
			}
		}
	}
}
