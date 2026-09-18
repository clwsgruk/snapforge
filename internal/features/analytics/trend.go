package analytics

import (
	"time"

	"github.com/clwsgruk/snapforge/internal/classifierstats"
)

func completeDailyBuckets(query classifierstats.Query, observed []classifierstats.Group) []classifierstats.Group {
	from, _ := time.Parse(time.RFC3339, query.From)
	to, _ := time.Parse(time.RFC3339, query.To)
	day := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC)

	byDate := make(map[string]classifierstats.Group, len(observed))
	for _, group := range observed {
		byDate[group.Key] = group
	}

	result := []classifierstats.Group{}

	for day.Before(to) {
		key := day.Format(time.DateOnly)
		group := byDate[key]
		group.Key = key
		result = append(result, group)
		day = day.AddDate(0, 0, 1)
	}

	return result
}
