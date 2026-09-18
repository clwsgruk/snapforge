package classifierstats

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"regexp"
	"strings"
)

var (
	errTrailingJSON = errors.New("redaction input must contain a single JSON value")
	credential      = regexp.MustCompile(`(?i)(authorization\s*[:=]\s*(?:bearer\s+|basic\s+)?|(?:token|password|secret|api[_-]?key|access[_-]?key)\s*[:=]\s*)[^\s,;"']+`)
	address         = regexp.MustCompile(`https?://[^\s<>"']+`)
	githubToken     = regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9_]{16,}|github_pat_[A-Za-z0-9_]{16,})\b`)
)

// Redact removes common credentials while retaining diagnostic hosts and paths.
// It is a display safeguard, not a claim that arbitrary log secrets are detectable.
func Redact(value string) string {
	value = address.ReplaceAllStringFunc(value, func(raw string) string {
		parsed, err := url.Parse(raw)
		if err != nil {
			return "[invalid URL]"
		}

		parsed.User = nil
		if parsed.RawQuery != "" {
			parsed.RawQuery = "redacted"
		}

		parsed.Fragment = ""

		return parsed.String()
	})

	return githubToken.ReplaceAllString(credential.ReplaceAllString(value, "${1}[redacted]"), "[redacted]")
}

// RedactJSON redacts string values while preserving keys and numeric values.
// Authorization fields, regardless of value type, are replaced with "[redacted]".
// The returned flag reports string redaction or authorization replacement, including
// authorization values already marked as redacted; formatting alone does not set it.
func RedactJSON(raw json.RawMessage) (json.RawMessage, bool, error) {
	if len(raw) == 0 {
		return json.RawMessage(`null`), false, nil
	}

	var value any

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()

	if err := decoder.Decode(&value); err != nil {
		return nil, false, err
	}

	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, false, err
		}

		return nil, false, errTrailingJSON
	}

	changed := false

	var walk func(any) any

	walk = func(v any) any {
		switch item := v.(type) {
		case string:
			clean := Redact(item)
			changed = changed || clean != item

			return clean
		case []any:
			for i := range item {
				item[i] = walk(item[i])
			}
		case map[string]any:
			for k, child := range item {
				if strings.EqualFold(k, "authorization") {
					item[k] = "[redacted]"
					changed = true
				} else {
					item[k] = walk(child)
				}
			}
		}

		return v
	}
	raw, err := json.Marshal(walk(value))

	return raw, changed, err
}
