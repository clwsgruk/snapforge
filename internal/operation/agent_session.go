package operation

import (
	"bytes"
	"encoding/json"
)

// AgentSession is the redacted evidence for one invocation. A missing CostUSD
// means the event stream did not contain a complete set of step costs.
type AgentSession struct {
	Model            string   `json:"model"`
	CostUSD          *float64 `json:"cost_usd"`
	Status           string   `json:"status"`
	Result           string   `json:"result"`
	Transcript       string   `json:"transcript"`
	TranscriptFormat string   `json:"transcript_format,omitempty"`
}

// IndentedTranscript prefixes each continuation line of assistant text with a tab.
// Historical transcripts have no format field and carry literal, unescaped lines.
const IndentedTranscript = "indented-v1"

const maxSessionTextRunes = 16 << 10

// MaxSessionBytes bounds two redacted text fields including JSON escaping.
const MaxSessionBytes = 256 << 10

// SessionText redacts transcript and result text before bounding its length.
func SessionText(text string) string { return redactDiagnostic(text, maxSessionTextRunes) }

// PublicSessionSafe requires the canonical record so duplicate, discarded and
// unknown fields cannot carry unreviewed content into public evidence.
func PublicSessionSafe(data []byte) bool {
	var session AgentSession
	if len(data) > MaxSessionBytes || json.Unmarshal(data, &session) != nil {
		return false
	}

	if session.TranscriptFormat != "" && session.TranscriptFormat != IndentedTranscript {
		return false
	}

	if session.Model == "" || session.Status == "" || !IsDiagnostic(session.Model) || !IsDiagnostic(session.Status) ||
		(session.CostUSD != nil && *session.CostUSD < 0) {
		return false
	}

	if diagnosticPass(session.Result, maxSessionTextRunes) != session.Result ||
		diagnosticPass(session.Transcript, maxSessionTextRunes) != session.Transcript {
		return false
	}

	canonical, err := json.Marshal(session)

	return err == nil && bytes.Equal(data, canonical)
}
