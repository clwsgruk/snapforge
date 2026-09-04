// Package diagnostic redacts and bounds text before it is logged or displayed.
package diagnostic

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// DefaultLimit is the maximum number of runes returned by Render.
const (
	DefaultLimit     = 1000
	truncationMarker = "…[truncated]"
)

var (
	ansiPattern          = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07]*(?:\x07|\x1b\\)|[ -/]*[@-~])`)
	urlPattern           = regexp.MustCompile(`(?i)\b(?:https?|ftp)://\S+`)
	authorizationPattern = regexp.MustCompile(`(?i)\b((?:proxy-)?authorization\s*:\s*(?:basic|bearer))\s+[^\s,;)}]+`)
	bearerPattern        = regexp.MustCompile(`(?i)\b(basic|bearer)\s+[^\s,;)}]+`)
	namedSecretPattern   = regexp.MustCompile(`(?i)\b(api[-_ ]?key|access[-_ ]?token|auth[-_ ]?token|client[-_ ]?secret|pass[-_ ]?word|passwd|pwd|token|secret)(\s*(?:=|:)\s*|\s+)([^\s,;)}]+)`)
)

// Render sanitizes value and truncates it to DefaultLimit runes.
func Render(value string) string { return RenderLimit(value, DefaultLimit) }

// RenderLimit sanitizes value and truncates it to limit runes.
func RenderLimit(value string, limit int) string {
	value = ansiPattern.ReplaceAllString(value, "")
	var clean strings.Builder
	for _, character := range value {
		if unicode.Is(unicode.Cf, character) {
			continue
		}
		if unicode.IsControl(character) && character != '\n' && character != '\r' && character != '\t' {
			clean.WriteRune(' ')
		} else {
			clean.WriteRune(character)
		}
	}
	value = urlPattern.ReplaceAllString(clean.String(), "[REDACTED URL]")
	value = regexp.MustCompile(`(?:\r\n|\r|\n)[ \t]+`).ReplaceAllString(value, " ")
	value = authorizationPattern.ReplaceAllString(value, "$1 [REDACTED]")
	value = bearerPattern.ReplaceAllString(value, "$1 [REDACTED]")
	value = namedSecretPattern.ReplaceAllString(value, "$1$2[REDACTED]")
	value = strings.Map(func(character rune) rune {
		if unicode.IsControl(character) {
			return ' '
		}
		return character
	}, value)
	if limit < 1 {
		return ""
	}
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	marker := []rune(truncationMarker)
	if limit <= len(marker) {
		return string(marker[:limit])
	}
	runes := []rune(value)
	return string(runes[:limit-len(marker)]) + truncationMarker
}
