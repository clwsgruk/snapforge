package state

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/classifierstats"
)

func TestClassifierReadsRejectInvalidTimeBounds(t *testing.T) {
	store := newTestStore(t)

	tests := []struct {
		name      string
		from      string
		to        string
		wantField string
	}{
		{name: "invalid From", from: "invalid", to: "2026-10-01T00:00:00Z", wantField: "From"},
		{name: "invalid To", from: "2026-09-01T00:00:00Z", to: "invalid", wantField: "To"},
		{name: "empty From", to: "2026-10-01T00:00:00Z", wantField: "From"},
		{name: "empty To", from: "2026-09-01T00:00:00Z", wantField: "To"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			query := classifierstats.Query{From: tc.from, To: tc.to, Limit: 25}

			_, pageErr := store.ClassifierPage(t.Context(), query)
			if _, ok := errors.AsType[*time.ParseError](pageErr); !ok {
				t.Errorf("ClassifierPage() error = %v, want time.ParseError", pageErr)
			}

			if pageErr == nil || !strings.Contains(pageErr.Error(), "query "+tc.wantField+":") {
				t.Errorf("ClassifierPage() error = %v, want field %q", pageErr, tc.wantField)
			}

			_, overviewErr := store.ClassifierOverview(t.Context(), query)
			if _, ok := errors.AsType[*time.ParseError](overviewErr); !ok {
				t.Errorf("ClassifierOverview() error = %v, want time.ParseError", overviewErr)
			}

			if overviewErr == nil || !strings.Contains(overviewErr.Error(), "query "+tc.wantField+":") {
				t.Errorf("ClassifierOverview() error = %v, want field %q", overviewErr, tc.wantField)
			}
		})
	}
}
