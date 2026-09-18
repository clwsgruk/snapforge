package analytics

import (
	"context"
	"errors"
	"io"
	"maps"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/classifierstats"

	"github.com/clwsgruk/snapforge/internal/state"
)

func TestQueryUTCDefaultsWithRealStore(t *testing.T) {
	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatalf("open analytics store: %v", err)
	}

	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close analytics store: %v", err)
		}
	})

	service := New(store)

	query, err := service.Query(t.Context(), url.Values{})
	if err != nil {
		t.Fatalf("parse default query: %v", err)
	}

	from, err := time.Parse(time.RFC3339, query.From)
	if err != nil {
		t.Fatalf("parse default from: %v", err)
	}

	to, err := time.Parse(time.RFC3339, query.To)
	if err != nil {
		t.Fatalf("parse default to: %v", err)
	}

	if to.Sub(from) != 30*24*time.Hour || query.Limit != 25 || query.AsOf != 0 {
		t.Fatalf("unexpected default query: %+v", query)
	}

	if from.Hour() != 0 || to.Hour() != 0 || from.Location() != time.UTC || to.Location() != time.UTC {
		t.Errorf("default dates are not UTC midnights: %+v", query)
	}
}

type analyticsStore struct {
	watermark      int64
	watermarkErr   error
	watermarkCalls int
	overview       classifierstats.Overview
	overviewErr    error
	overviewQuery  classifierstats.Query
}

func (s *analyticsStore) ClassifierWatermark(context.Context) (int64, error) {
	s.watermarkCalls++

	return s.watermark, s.watermarkErr
}

func (s *analyticsStore) ClassifierOverview(_ context.Context, query classifierstats.Query) (classifierstats.Overview, error) {
	s.overviewQuery = query

	return s.overview, s.overviewErr
}

var errUnexpectedAnalyticsRead = errors.New("unexpected analytics store read")

func (*analyticsStore) ClassifierPage(context.Context, classifierstats.Query) (classifierstats.Page, error) {
	return classifierstats.Page{}, errUnexpectedAnalyticsRead
}

func (*analyticsStore) ClassifierDetail(context.Context, int64) (classifierstats.Detail, error) {
	return classifierstats.Detail{}, errUnexpectedAnalyticsRead
}

func TestQueryRejectsInvalidFiltersBeforePersistence(t *testing.T) {
	for _, tc := range []struct{ name, raw string }{
		{name: "limit above maximum", raw: "limit=101"},
		{name: "zero limit", raw: "limit=0"},
		{name: "nonnumeric limit", raw: "limit=abc"},
		{name: "negative cursor", raw: "cursor=-1"},
		{name: "overflow cursor", raw: "cursor=9223372036854775808"},
		{name: "nonnumeric snapshot", raw: "as_of=abc"},
		{name: "negative snapshot", raw: "as_of=-1"},
		{name: "malformed from", raw: "from=tomorrow"},
		{name: "malformed to", raw: "to=tomorrow"},
		{name: "overlong range", raw: "from=2026-01-01T00:00:00Z&to=2028-01-01T00:00:00Z"},
		{name: "zero range", raw: "from=2026-09-18T00:00:00Z&to=2026-09-18T00:00:00Z"},
		{name: "reversed range", raw: "from=2026-09-19T00:00:00Z&to=2026-09-18T00:00:00Z"},
		{name: "range one second above maximum", raw: "from=2026-01-01T00:00:00Z&to=2027-01-02T00:00:01Z"},
		{name: "unknown producer", raw: "producer=human"},
		{name: "unknown origin", raw: "origin=reclassified"},
		{name: "unknown role", raw: "match_role=authoritative"},
		{name: "unknown disposition", raw: "disposition=broken"},
		{name: "overlong repository", raw: "repository=" + strings.Repeat("r", 201)},
		{name: "overlong classifier", raw: "classifier=" + strings.Repeat("c", 201)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			values, err := url.ParseQuery(tc.raw)
			if err != nil {
				t.Fatalf("parse test values: %v", err)
			}

			store := &analyticsStore{watermark: 90}

			_, err = New(store).Query(t.Context(), values)
			if !errors.Is(err, ErrInvalidQuery) {
				t.Errorf("Query error = %v, want %v", err, ErrInvalidQuery)
			}

			if store.watermarkCalls != 0 {
				t.Errorf("watermark calls = %d, want zero", store.watermarkCalls)
			}
		})
	}
}

func TestQuerySnapshotAndNormalization(t *testing.T) {
	const (
		from = "2026-01-01T00:00:00Z"
		to   = "2026-01-02T00:00:00Z"
	)
	for _, tc := range []struct {
		name         string
		values       url.Values
		want         classifierstats.Query
		wantErr      error
		watermarkErr error
	}{
		{
			name: "implicit snapshot",
			want: classifierstats.Query{
				From:  from,
				To:    to,
				Limit: 25,
				AsOf:  90,
			},
		},
		{
			name:   "explicit zero",
			values: url.Values{"as_of": {"0"}},
			want: classifierstats.Query{
				From:  from,
				To:    to,
				Limit: 25,
			},
		},
		{
			name:   "empty snapshot pins zero",
			values: url.Values{"as_of": {""}},
			want: classifierstats.Query{
				From:  from,
				To:    to,
				Limit: 25,
			},
		},
		{
			name:   "equal watermark",
			values: url.Values{"as_of": {"90"}},
			want: classifierstats.Query{
				From:  from,
				To:    to,
				Limit: 25,
				AsOf:  90,
			},
		},
		{
			name:    "ahead of watermark",
			values:  url.Values{"as_of": {"91"}},
			wantErr: ErrInvalidQuery,
		},
		{
			name:         "watermark failure",
			watermarkErr: io.ErrUnexpectedEOF,
			wantErr:      io.ErrUnexpectedEOF,
		},
		{
			name:   "minimum limit",
			values: url.Values{"limit": {"1"}},
			want: classifierstats.Query{
				From:  from,
				To:    to,
				Limit: 1,
				AsOf:  90,
			},
		},
		{
			name: "maximum limit and cursor",
			values: url.Values{
				"limit":  {"100"},
				"cursor": {"9223372036854775807"},
			},
			want: classifierstats.Query{
				From:   from,
				To:     to,
				Limit:  100,
				AsOf:   90,
				Cursor: 9223372036854775807,
			},
		},
		{
			name:   "maximum range",
			values: url.Values{"to": {"2027-01-02T00:00:00Z"}},
			want: classifierstats.Query{
				From:  from,
				To:    "2027-01-02T00:00:00Z",
				Limit: 25,
				AsOf:  90,
			},
		},
		{
			name:   "offset and fraction normalize",
			values: url.Values{"from": {"2026-01-01T01:00:00.123+01:00"}},
			want: classifierstats.Query{
				From:  "2026-01-01T00:00:00.123Z",
				To:    to,
				Limit: 25,
				AsOf:  90,
			},
		},
		{
			name: "nondefault filters",
			values: url.Values{
				"repository":  {"owner/repo"},
				"classifier":  {"desktop"},
				"disposition": {"non-transient"},
				"match_role":  {"supporting"},
				"origin":      {"historical-replay"},
				"producer":    {"agent"},
			},
			want: classifierstats.Query{
				Repository:  "owner/repo",
				Classifier:  "desktop",
				Disposition: "non-transient",
				Role:        "supporting",
				Origin:      "historical-replay",
				Producer:    "agent",
				From:        from,
				To:          to,
				Limit:       25,
				AsOf:        90,
			},
		},
		{
			name: "maximum filter lengths",
			values: url.Values{
				"repository": {strings.Repeat("r", 200)},
				"classifier": {strings.Repeat("c", 200)},
			},
			want: classifierstats.Query{
				Repository: strings.Repeat("r", 200),
				Classifier: strings.Repeat("c", 200),
				From:       from,
				To:         to,
				Limit:      25,
				AsOf:       90,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			values := url.Values{"from": {from}, "to": {to}}
			maps.Copy(values, tc.values)

			store := &analyticsStore{watermark: 90, watermarkErr: tc.watermarkErr}

			got, err := New(store).Query(t.Context(), values)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Query error = %v, want %v", err, tc.wantErr)
			}

			if store.watermarkCalls != 1 {
				t.Errorf("watermark calls = %d, want 1", store.watermarkCalls)
			}

			if tc.watermarkErr != nil && errors.Is(err, ErrInvalidQuery) {
				t.Error("storage failure classified as invalid query")
			}

			if tc.wantErr == nil && got != tc.want {
				t.Errorf("Query = %+v, want %+v", got, tc.want)
			}
		})
	}
}
