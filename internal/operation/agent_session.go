package operation

import (
	"bytes"
	"encoding/json"
	"strings"
)

// AgentSession is the redacted evidence for one invocation. A missing CostUSD
// means the event stream did not contain a complete set of step costs.
type AgentSession struct {
	ValidatedFor     AgentPurpose    `json:"validated_for,omitempty"`
	Answer           json.RawMessage `json:"answer,omitempty"`
	Model            string          `json:"model"`
	CostUSD          *float64        `json:"cost_usd"`
	Status           string          `json:"status"`
	Result           string          `json:"result"`
	Transcript       string          `json:"transcript"`
	TranscriptFormat string          `json:"transcript_format,omitempty"`
	Patches          []SessionPatch  `json:"patches,omitempty"`
}

// IndentedTranscript prefixes each continuation line of assistant text with a tab.
// Historical transcripts have no format field and carry literal, unescaped lines.
const IndentedTranscript = "indented-v1"

const maxSessionTextRunes = 16 << 10

// MaxToolDetailBytes bounds additional transcript space for per-call summaries.
const MaxToolDetailBytes = 8 << 10

// MaxSessionBytes bounds two redacted text fields including JSON escaping.
const MaxSessionBytes = 256 << 10

// SessionText redacts transcript and result text before bounding its length.
func SessionText(text string) string { return redactDiagnostic(text, maxSessionTextRunes) }

// TranscriptText reserves additional room for indented tool detail lines.
func TranscriptText(text string) string {
	return strings.TrimSpace(checkedToolLines(redactDiagnostic(text, maxSessionTextRunes+MaxToolDetailBytes)))
}

// Check the canonical summary again after transcript-level redaction and
// truncation. A partial last detail must never look like a complete command.
func checkedToolLines(text string) string {
	lines := strings.Split(text, "\n")
	kept := lines[:0]
	tool := ""
	afterTool := false
	spent := 0

	for _, line := range lines {
		if afterTool && strings.HasPrefix(line, "\t") {
			detail := line[1:]

			size := len(line) + 1
			if detail != "" && size <= MaxToolDetailBytes-spent && ToolSummary(tool, detail) == detail {
				kept = append(kept, line)
				spent += size
			} else if strings.HasSuffix(line, truncationMarker) {
				kept = append(kept, "[truncated]")
			}

			tool = "" // At most one detail belongs to each call.

			continue
		}

		var label string

		label, afterTool = strings.CutPrefix(line, "Tool: ")
		tool, _, _ = strings.Cut(label, " ")

		kept = append(kept, line)
	}

	return strings.Join(kept, "\n")
}

// PublicSessionSafe requires the canonical record so duplicate, discarded and
// unknown fields cannot carry unreviewed content into public evidence.
func PublicSessionSafe(data []byte) bool {
	return publicSessionSafe(data, "")
}

func publicSessionSafe(data []byte, purpose AgentPurpose) bool {
	var session AgentSession
	if len(data) > MaxSessionBytes || json.Unmarshal(data, &session) != nil {
		return false
	}

	if (purpose != "" && session.ValidatedFor != "" && session.ValidatedFor != purpose) || !session.safeAnswer() {
		return false
	}

	if session.TranscriptFormat != "" && session.TranscriptFormat != IndentedTranscript {
		return false
	}

	if len(session.Patches) > 0 && (session.TranscriptFormat != IndentedTranscript || len(publishedPatches(session.Transcript, session.Patches)) != len(session.Patches)) {
		return false
	}

	if session.Model == "" || session.Status == "" || !IsDiagnostic(session.Model) || !IsDiagnostic(session.Status) ||
		(session.CostUSD != nil && *session.CostUSD < 0) {
		return false
	}

	limit := maxSessionTextRunes
	if session.TranscriptFormat == IndentedTranscript {
		limit += MaxToolDetailBytes

		if checkedToolLines(session.Transcript) != session.Transcript {
			return false
		}
	}

	if diagnosticPass(session.Result, maxSessionTextRunes) != session.Result ||
		diagnosticPass(session.Transcript, limit) != session.Transcript {
		return false
	}

	canonical, err := json.Marshal(session)

	return err == nil && bytes.Equal(data, canonical)
}
