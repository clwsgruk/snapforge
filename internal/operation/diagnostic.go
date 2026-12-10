package operation

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/clwsgruk/snapforge/internal/observation"
)

// MaxDiagnosticRunes bounds envelope reason text.
const MaxDiagnosticRunes = 2000

const (
	truncationMarker = "…[truncated]"
	// withheldDiagnostic replaces text that redaction cannot bring to a fixed point.
	withheldDiagnostic  = "[diagnostic withheld]"
	maxDiagnosticPasses = 8
)

const credentialAssignmentName = `(?i)\b((?:[a-z0-9_]+_(?:credentials|key|secret|token)\s*[:=]\s*|(?:credentials|secret|token)=))`

var (
	// Only CSI and OSC sequences consume their payload here. A bare ESC is
	// deleted as a control below, without also consuming a credential's prefix.
	ansiSequence = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07]*(?:\x07|\x1b\\))`)
	privateKey   = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)`)
	// Credential assignments preserve environment-style names while redacting
	// unquoted and matching single- or double-quoted values. Bare key= is left
	// alone because cache and sort terminology is common prose; bare token= is
	// retained only without spaces, so "the token = ..." also stays prose.
	credentialAssignment   = regexp.MustCompile(credentialAssignmentName + `[^\s,;"']+`)
	doubleQuotedAssignment = regexp.MustCompile(credentialAssignmentName + `"[^"]*"`)
	singleQuotedAssignment = regexp.MustCompile(credentialAssignmentName + `'[^']*'`)
	// authorizationHeader redacts the credential after an optional scheme,
	// including GitHub's "Authorization: token <value>" form.
	authorizationHeader  = regexp.MustCompile(`(?i)\b((?:proxy-)?authorization["']?\s*[:=]\s*["']?)(?:(?:token|bearer|basic)\s+)?[^\s,;"']+`)
	jsonSecret           = regexp.MustCompile(`(?i)("(?:password|passwd|secret|client[_-]?secret|token|access[_-]?token|refresh[_-]?token|api[_-]?key|access[_-]?key|private[_-]?key|[a-z0-9_]+_(?:credentials|key|secret|token))"\s*:\s*")(?:[^"\\]|\\.)*(")`)
	bearerToken          = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`)
	jsonWebToken         = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}`)
	providerToken        = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}`)
	awsAccessKey         = regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)
	hexToken             = regexp.MustCompile(`(?i)\b(token\s+)[0-9a-f]{40}\b`)
	diagnosticCredential = regexp.MustCompile(`(?i)(authorization\s*[:=]\s*(?:bearer\s+|basic\s+)?|(?:token|password|secret|api[_-]?key|access[_-]?key)\s*[:=]\s*)[^\s,;"']+`)
	diagnosticURL        = regexp.MustCompile(`https?://[^\s<>"']+`)
	githubToken          = regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9_]{16,}|github_pat_[A-Za-z0-9_]{16,})\b`)
	proseTokenAssignment = regexp.MustCompile(`(?i)(\btoken\s+=\s*)([^\s,;"']+)`)
)

// Diagnostic returns text suitable for an envelope reason or any other
// published diagnostic: terminal escapes and control characters are removed,
// common credentials are redacted and the result is capped at
// MaxDiagnosticRunes. Diagnostic is idempotent, so IsDiagnostic can verify
// that published text was produced by it. Redaction is a safeguard, not a
// guarantee that arbitrary secrets are found; callers still keep credentials
// out of diagnostic sources.
func Diagnostic(text string) string {
	return redactDiagnostic(text, MaxDiagnosticRunes)
}

func redactDiagnostic(text string, limit int) string {
	for range maxDiagnosticPasses {
		next := diagnosticPass(text, limit)
		if next == text {
			return text
		}

		text = next
	}

	return withheldDiagnostic
}

// IsDiagnostic reports whether text is already redacted, bounded diagnostic
// text, that is, whether Diagnostic would leave it unchanged.
func IsDiagnostic(text string) bool {
	return diagnosticPass(text, MaxDiagnosticRunes) == text
}

// defaultIgnorable implements Unicode's derived Default_Ignorable_Code_Point
// property from the tables exposed by the standard library.
func defaultIgnorable(character rune) bool {
	return unicode.Is(unicode.Cf, character) ||
		unicode.Is(unicode.Other_Default_Ignorable_Code_Point, character) ||
		unicode.Is(unicode.Variation_Selector, character)
}

// redactDiagnosticCredentials keeps bare, spaced token assignments out of the
// general credential-assignment rule. Values are still checked separately
// so a recognisable credential cannot hide in prose such as "token = <value>".
func redactDiagnosticCredentials(text string) string {
	matches := proseTokenAssignment.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return redactDiagnosticText(text)
	}

	var redacted strings.Builder

	previous := 0

	for _, match := range matches {
		redacted.WriteString(redactDiagnosticText(text[previous:match[0]]))
		redacted.WriteString(text[match[2]:match[3]])
		redacted.WriteString(redactDiagnosticText(text[match[4]:match[5]]))
		previous = match[1]
	}

	redacted.WriteString(redactDiagnosticText(text[previous:]))

	return redacted.String()
}

func redactDiagnosticText(value string) string {
	value = diagnosticURL.ReplaceAllStringFunc(value, func(raw string) string {
		parsed, err := url.Parse(raw)
		if err != nil {
			return "[invalid URL]"
		}

		parsed.User = nil
		if parsed.RawQuery != "" && !observation.PublicReleaseURL(strings.TrimRight(raw, ")")) {
			parsed.RawQuery = "redacted"
		}

		parsed.Fragment = ""

		return parsed.String()
	})

	return githubToken.ReplaceAllString(diagnosticCredential.ReplaceAllString(value, "${1}[redacted]"), "[redacted]")
}

func diagnosticPass(text string, limit int) string {
	text = strings.ToValidUTF8(text, "\uFFFD")
	text = ansiSequence.ReplaceAllString(text, "")
	text = strings.Map(func(character rune) rune {
		switch {
		case character == '\n' || character == '\t':
			return character
		case defaultIgnorable(character):
			// Default-ignorable characters such as zero-width spaces, combining
			// joiners and variation selectors are deleted, not spaced, so they
			// cannot split a credential to evade redaction.
			return -1
		case unicode.IsControl(character):
			// Other control characters are deleted for the same reason.
			return -1
		default:
			return character
		}
	}, text)
	text = privateKey.ReplaceAllString(text, "[redacted private key]")
	text = doubleQuotedAssignment.ReplaceAllString(text, `${1}"[redacted]"`)
	text = singleQuotedAssignment.ReplaceAllString(text, `${1}'[redacted]'`)
	text = credentialAssignment.ReplaceAllString(text, "${1}[redacted]")
	text = authorizationHeader.ReplaceAllString(text, "${1}[redacted]")
	text = jsonSecret.ReplaceAllString(text, "${1}[redacted]${2}")
	text = redactDiagnosticCredentials(text)
	text = bearerToken.ReplaceAllString(text, "$1 [redacted]")
	text = jsonWebToken.ReplaceAllString(text, "[redacted]")
	text = providerToken.ReplaceAllString(text, "[redacted]")
	text = awsAccessKey.ReplaceAllString(text, "[redacted]")
	text = hexToken.ReplaceAllString(text, "${1}[redacted]")
	text = strings.TrimSpace(text)

	if utf8.RuneCountInString(text) <= limit {
		return text
	}

	runes := []rune(text)

	return string(runes[:limit-utf8.RuneCountInString(truncationMarker)]) + truncationMarker
}
