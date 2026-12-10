package agentruntime

import (
	"bytes"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/go-json-experiment/json/jsontext"
)

// JSON positions count only LF. Markdown fences also admit other line breaks.
var markdownLineBreak = regexp.MustCompile("\r\n|[\r\n\v\f\x1c-\x1e\u0085\u2028\u2029]")

// The decoder owns the grammar. After a failed read, inspect its last complete
// token and the next delimiter to report what was expected. Never interpolate
// the library error: it quotes private names, values and JSON pointers.
func answerSyntax(text []byte, decoder *jsontext.Decoder) operation.ClassificationRejection {
	lines := markdownLineBreak.Split(strings.TrimSpace(string(text)), -1)
	if len(lines) >= 3 && lines[len(lines)-1] == "```" {
		first := strings.TrimRightFunc(strings.ToLower(lines[0]), unicode.IsSpace)
		if first == "```" || first == "```json" {
			return operation.ClassificationRejection{Reason: "markdown-fence"}
		}
	}

	pos := nextAnswerByte(text, int(decoder.InputOffset()))
	container, count := decoder.StackIndex(decoder.StackDepth())

	switch {
	case container == jsontext.KindBeginObject && count%2 == 1:
		if pos == len(text) || text[pos] != ':' {
			return answerPosition(text, "expected-colon", pos)
		}

		pos = nextAnswerByte(text, pos+1)
	case count > 0:
		if pos == len(text) || text[pos] != ',' {
			return answerPosition(text, "expected-comma", pos)
		}

		pos = nextAnswerByte(text, pos+1)
	}

	if pos < len(text) && text[pos] == '"' {
		return answerStringError(text, pos)
	}

	if container == jsontext.KindBeginObject && count%2 == 0 {
		return answerPosition(text, "expected-property-name", pos)
	}

	return answerValueError(text, pos, container)
}

var answerNumber = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?`)

func answerValueError(text []byte, pos int, container jsontext.Kind) operation.ClassificationRejection {
	rest := text[pos:]
	// The legacy adapter treated the nonstandard JSON constants as a generic
	// syntax error. A malformed number can instead have a complete JSON prefix.
	if bytes.HasPrefix(rest, []byte("NaN")) || bytes.HasPrefix(rest, []byte("Infinity")) || bytes.HasPrefix(rest, []byte("-Infinity")) {
		return operation.ClassificationRejection{Reason: "invalid-json"}
	}

	if prefix := answerNumber.Find(rest); len(prefix) > 0 {
		reason := "expected-comma"
		if container == jsontext.KindInvalid {
			reason = "extra-data"
		}

		return answerPosition(text, reason, pos+len(prefix))
	}

	return answerPosition(text, "expected-value", pos)
}

func answerStringError(text []byte, start int) operation.ClassificationRejection {
	for pos := start + 1; pos < len(text); pos++ {
		switch {
		case text[pos] < 0x20:
			return answerPosition(text, "invalid-control", pos)
		case text[pos] == '"':
			// All escapes were syntactically complete. The strict decoder can
			// still reject an unpaired UTF-16 surrogate in this string.
			return operation.ClassificationRejection{Reason: "invalid-json"}
		case text[pos] == '\\':
			if pos+1 == len(text) {
				return answerPosition(text, "unterminated-string", start)
			}

			end, valid := answerEscape(text, pos)
			if !valid {
				return answerPosition(text, "invalid-escape", end)
			}

			pos = end
		}
	}

	return answerPosition(text, "unterminated-string", start)
}

// Return the last byte of a complete escape, or where a malformed escape began.
func answerEscape(text []byte, pos int) (int, bool) {
	if text[pos+1] == 'u' {
		if pos+6 > len(text) || !hexEscape(text[pos+2:pos+6]) {
			return pos + 1, false
		}

		return pos + 5, true
	}

	if !strings.ContainsRune(`"\/bfnrt`, rune(text[pos+1])) {
		return pos, false
	}

	return pos + 1, true
}

func hexEscape(digits []byte) bool {
	for _, digit := range digits {
		if !strings.ContainsRune("0123456789abcdefABCDEF", rune(digit)) {
			return false
		}
	}

	return true
}

func nextAnswerByte(text []byte, pos int) int {
	return len(text) - len(bytes.TrimLeft(text[pos:], " \t\r\n"))
}

func answerPosition(text []byte, reason string, pos int) operation.ClassificationRejection {
	before := text[:pos]
	lastLine := before[bytes.LastIndexByte(before, '\n')+1:]

	return operation.ClassificationRejection{Reason: reason, Line: 1 + bytes.Count(before, []byte("\n")), Column: 1 + utf8.RuneCount(lastLine)}
}
