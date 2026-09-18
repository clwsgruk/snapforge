package classifierstats

import "time"

// TimestampFormat gives SQLite text timestamps a consistent lexical ordering,
// including subsecond boundaries. API clients may still submit RFC3339 values.
const TimestampFormat = "2006-01-02T15:04:05.000000000Z"

// NormalizeTimestamp converts an RFC3339 timestamp to sortable UTC text.
func NormalizeTimestamp(value string) (string, error) {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return "", err
	}

	return parsed.UTC().Format(TimestampFormat), nil
}
