// Package analytics exposes immutable classifier history and coverage, independently
// of action selection and the dashboard's latest-observation projection.
package analytics

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/clwsgruk/snapforge/internal/classifierstats"
)

// ErrInvalidQuery identifies invalid client filters rather than storage failures.
var ErrInvalidQuery = errors.New("invalid analytics query")

// Store is the read contract consumed by analytics.
type Store interface {
	ClassifierWatermark(context.Context) (int64, error)
	ClassifierOverview(context.Context, classifierstats.Query) (classifierstats.Overview, error)
	ClassifierPage(context.Context, classifierstats.Query) (classifierstats.Page, error)
	ClassifierDetail(context.Context, int64) (classifierstats.Detail, error)
}

// Service validates requests before passing a bounded query to persistence.
type Service struct{ store Store }

// New assembles the read-only analytics feature.
func New(store Store) *Service { return &Service{store: store} }

// Query validates filters and obtains an immutable snapshot high-water mark.
func (s *Service) Query(ctx context.Context, values url.Values) (classifierstats.Query, error) {
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)

	q := classifierstats.Query{
		Repository:  values.Get("repository"),
		Classifier:  values.Get("classifier"),
		Disposition: values.Get("disposition"),
		Role:        values.Get("match_role"),
		Origin:      values.Get("origin"),
		Producer:    values.Get("producer"),
		From:        today.AddDate(0, 0, -29).Format(time.RFC3339),
		To:          today.AddDate(0, 0, 1).Format(time.RFC3339),
		Limit:       25,
	}
	for _, v := range []string{q.Repository, q.Classifier} {
		if len(v) > 200 {
			return q, fmt.Errorf("%w: filter is too long", ErrInvalidQuery)
		}
	}

	for _, item := range []struct {
		value   string
		allowed []string
	}{
		{q.Disposition, []string{"", "transient", "non-transient", "blocked", "unknown"}},
		{q.Role, []string{"", "representative", "supporting", "weak", "conflict", "review-only", "unavailable"}},
		{q.Origin, []string{"", "live", "backfill", "historical-replay", "all"}},
		{q.Producer, []string{"", "deterministic", "agent", "all"}},
	} {
		found := false
		for _, a := range item.allowed {
			found = found || item.value == a
		}

		if !found {
			return q, fmt.Errorf("%w: invalid analytics filter", ErrInvalidQuery)
		}
	}

	for key, target := range map[string]*string{"from": &q.From, "to": &q.To} {
		if raw := values.Get(key); raw != "" {
			v, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				return q, fmt.Errorf("%w: dates must be RFC3339 timestamps", ErrInvalidQuery)
			}

			*target = v.UTC().Format(time.RFC3339Nano)
		}
	}

	from, _ := time.Parse(time.RFC3339, q.From)

	to, _ := time.Parse(time.RFC3339, q.To)
	if !to.After(from) || to.Sub(from) > 366*24*time.Hour {
		return q, fmt.Errorf("%w: date range must be positive and at most 366 days", ErrInvalidQuery)
	}

	for key, target := range map[string]*int64{"as_of": &q.AsOf, "cursor": &q.Cursor} {
		if raw := values.Get(key); raw != "" {
			v, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || v < 0 {
				return q, fmt.Errorf("%w: cursor and as_of must be nonnegative integers", ErrInvalidQuery)
			}

			*target = v
		}
	}

	if raw := values.Get("limit"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > 100 {
			return q, fmt.Errorf("%w: limit must be between 1 and 100", ErrInvalidQuery)
		}

		q.Limit = v
	}

	watermark, err := s.store.ClassifierWatermark(ctx)
	if err != nil {
		return q, fmt.Errorf("read analytics snapshot: %w", err)
	}

	if !values.Has("as_of") {
		q.AsOf = watermark
	} else if q.AsOf > watermark {
		return q, fmt.Errorf("%w: as_of is ahead of the current snapshot", ErrInvalidQuery)
	}

	return q, nil
}

// Overview aggregates the canonical population pinned by Query.
func (s *Service) Overview(ctx context.Context, q classifierstats.Query) (classifierstats.Overview, error) {
	overview, err := s.store.ClassifierOverview(ctx, q)
	if err != nil {
		return overview, err
	}

	overview.Days = completeDailyBuckets(q, overview.Days)

	return overview, nil
}

// Page reads one stable page pinned by Query.
func (s *Service) Page(ctx context.Context, q classifierstats.Query) (classifierstats.Page, error) {
	return s.store.ClassifierPage(ctx, q)
}

// Detail retrieves one immutable match and its job evidence.
func (s *Service) Detail(ctx context.Context, id int64) (classifierstats.Detail, error) {
	return s.store.ClassifierDetail(ctx, id)
}
