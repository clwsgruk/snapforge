package analytics

import (
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/clwsgruk/snapforge/internal/classifierstats"
)

func TestCompleteDailyBuckets(t *testing.T) {
	for _, tc := range []struct {
		name     string
		query    classifierstats.Query
		observed []classifierstats.Group
		want     []classifierstats.Group
	}{
		{
			name:  "empty observations",
			query: classifierstats.Query{From: "2026-01-01T00:00:00Z", To: "2026-01-03T00:00:00Z"},
			want:  []classifierstats.Group{{Key: "2026-01-01"}, {Key: "2026-01-02"}},
		},
		{
			name:     "unsorted observations and missing middle day",
			query:    classifierstats.Query{From: "2026-01-01T00:00:00Z", To: "2026-01-04T00:00:00Z"},
			observed: []classifierstats.Group{{Key: "2026-01-03", Matches: 7, Jobs: 2}, {Key: "2026-01-01", Matches: 3, Jobs: 1}},
			want:     []classifierstats.Group{{Key: "2026-01-01", Matches: 3, Jobs: 1}, {Key: "2026-01-02"}, {Key: "2026-01-03", Matches: 7, Jobs: 2}},
		},
		{
			name:     "exclusive midnight end",
			query:    classifierstats.Query{From: "2026-01-01T12:00:00Z", To: "2026-01-02T00:00:00Z"},
			observed: []classifierstats.Group{{Key: "2026-01-01", Matches: 4, Jobs: 2}},
			want:     []classifierstats.Group{{Key: "2026-01-01", Matches: 4, Jobs: 2}},
		},
		{
			name:  "partial first and last days",
			query: classifierstats.Query{From: "2026-01-01T12:00:00Z", To: "2026-01-02T12:00:00Z"},
			want:  []classifierstats.Group{{Key: "2026-01-01"}, {Key: "2026-01-02"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := completeDailyBuckets(tc.query, tc.observed)
			if !slices.Equal(got, tc.want) {
				t.Errorf("daily buckets = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestOverviewCompletesDaysAndRetainsPopulation(t *testing.T) {
	query := classifierstats.Query{From: "2026-01-01T00:00:00Z", To: "2026-01-03T00:00:00Z", AsOf: 42}
	original := classifierstats.Overview{
		AsOf: 42, Matches: 7, Jobs: 3, Repositories: 2, Incomplete: 1,
		Health:           classifierstats.Health{UnmatchedJobs: 8, ExcludedJobs: 4, FailedEvaluations: 2},
		Days:             []classifierstats.Group{{Key: "2026-01-02", Matches: 7, Jobs: 3}},
		Classifiers:      []classifierstats.Group{{Key: "desktop", Matches: 7, Jobs: 3}},
		Policies:         []classifierstats.Group{{Key: "current", Matches: 7, Jobs: 3}},
		RepositoryFacets: []string{"owner/repo"}, ClassifierFacets: []string{"desktop"},
	}
	originalDays := slices.Clone(original.Days)

	store := &analyticsStore{overview: original}

	got, err := New(store).Overview(t.Context(), query)
	if err != nil {
		t.Fatalf("read overview: %v", err)
	}

	if store.overviewQuery != query {
		t.Errorf("store query = %+v, want %+v", store.overviewQuery, query)
	}

	if got.AsOf != original.AsOf {
		t.Errorf("snapshot = %d, want %d", got.AsOf, original.AsOf)
	}

	for _, tc := range []struct {
		name      string
		got, want int
	}{
		{name: "matches", got: got.Matches, want: 7},
		{name: "jobs", got: got.Jobs, want: 3},
		{name: "repositories", got: got.Repositories, want: 2},
		{name: "incomplete", got: got.Incomplete, want: 1},
		{name: "unmatched health population", got: got.Health.UnmatchedJobs, want: 8},
		{name: "excluded health population", got: got.Health.ExcludedJobs, want: 4},
		{name: "failed evaluations", got: got.Health.FailedEvaluations, want: 2},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %d, want %d", tc.name, tc.got, tc.want)
		}
	}

	if !slices.Equal(got.Days, []classifierstats.Group{{Key: "2026-01-01"}, {Key: "2026-01-02", Matches: 7, Jobs: 3}}) {
		t.Errorf("completed days = %+v", got.Days)
	}

	if !slices.Equal(got.Classifiers, original.Classifiers) {
		t.Errorf("classifiers = %+v, want %+v", got.Classifiers, original.Classifiers)
	}

	if !slices.Equal(got.Policies, original.Policies) {
		t.Errorf("policies = %+v, want %+v", got.Policies, original.Policies)
	}

	if !slices.Equal(got.RepositoryFacets, original.RepositoryFacets) {
		t.Errorf("repository facets = %v, want %v", got.RepositoryFacets, original.RepositoryFacets)
	}

	if !slices.Equal(got.ClassifierFacets, original.ClassifierFacets) {
		t.Errorf("classifier facets = %v, want %v", got.ClassifierFacets, original.ClassifierFacets)
	}

	if !slices.Equal(store.overview.Days, originalDays) {
		t.Errorf("original days mutated: %+v", store.overview.Days)
	}
}

func TestOverviewPreservesStoreError(t *testing.T) {
	store := &analyticsStore{overviewErr: io.ErrUnexpectedEOF}

	_, err := New(store).Overview(t.Context(), classifierstats.Query{From: "2026-01-01T00:00:00Z", To: "2026-01-02T00:00:00Z"})
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("overview error = %v, want %v", err, io.ErrUnexpectedEOF)
	}
}
