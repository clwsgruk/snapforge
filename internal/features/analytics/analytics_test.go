package analytics

import (
	"net/url"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/state"
)

func TestQueryValidationAndUTCDefaults(t *testing.T) {
	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatalf("open analytics store: %v", err)
	}
	defer func() { _ = store.Close() }()

	service := New(store)

	query, err := service.Query(t.Context(), url.Values{})
	if err != nil {
		t.Fatalf("parse default query: %v", err)
	}

	from, _ := time.Parse(time.RFC3339, query.From)

	to, _ := time.Parse(time.RFC3339, query.To)
	if to.Sub(from) != 30*24*time.Hour || query.Limit != 25 || query.AsOf != 0 {
		t.Fatalf("unexpected default query: %+v", query)
	}

	for _, raw := range []string{
		"limit=101", "limit=0", "cursor=-1", "as_of=abc", "from=tomorrow",
		"from=2026-01-01T00:00:00Z&to=2028-01-01T00:00:00Z",
		"from=2026-09-18T00:00:00Z&to=2026-09-18T00:00:00Z",
		"producer=human", "origin=reclassified", "match_role=authoritative", "disposition=broken",
	} {
		t.Run(raw, func(t *testing.T) {
			values, err := url.ParseQuery(raw)
			if err != nil {
				t.Fatalf("parse test query: %v", err)
			}

			_, queryErr := service.Query(t.Context(), values)
			if queryErr == nil {
				t.Fatalf("accepted invalid query %q", raw)
			}
		})
	}
}
