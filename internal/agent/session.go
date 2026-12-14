package agent

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"syscall"

	"github.com/clwsgruk/snapforge/internal/operation"
)

func (r *EvidenceRecorder) recordSessions(input RunInput, model, directory string, result Result, runErr error, willRetry bool) error {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	key, err := providerCredential(input.Profile.credentialPath)
	if err != nil {
		return err
	}

	status := result.Status
	if status == "" {
		status = ResultCompleted
	}

	if runErr != nil {
		status = FailureStage(runErr)
		if status == "" {
			status = "worker-error"
		}
	}

	final := operation.AgentSession{Model: model, Status: status, TranscriptFormat: operation.IndentedTranscript, Result: publicSessionText(result.description(), key, operation.SessionText)}

	if diagnostic := ResultDiagnostic(runErr); diagnostic != "" {
		final.Result = diagnostic
		if willRetry {
			final.Status = "retried"
		}
	}

	if runErr == nil {
		final.ValidatedFor, final.Answer = result.validatedFor, result.publicAnswer
	}

	first := final

	_, err = root.Lstat("retry-events.jsonl")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	retry := input.Task.Purpose == Classify && err == nil
	if retry {
		first.ValidatedFor, first.Answer = "", nil
		first.Status, first.Result = "retried", "The classifier answer required a format retry."
	}

	if err := r.saveSession(root, input, key, "-session.json", "transcript.jsonl", first, !retry && runErr == nil); err != nil {
		return err
	}

	if retry {
		return r.saveSession(root, input, key, "-retry-session.json", "retry-events.jsonl", final, runErr == nil)
	}

	return nil
}

func (r *EvidenceRecorder) saveSession(root *os.Root, input RunInput, key []byte, name, events string, session operation.AgentSession, includeFinal bool) error {
	if session.ValidatedFor != "" && len(session.Answer) == 0 {
		includeFinal = false
	}

	activity := readSession(root, events, key, includeFinal)

	session.Transcript, session.CostUSD, session.Patches = activity.text, activity.cost, activity.patches
	if input.Task.Purpose == Classify {
		stage := session.Status
		if stage == "retried" {
			stage = activity.retryStage
		}

		if message := readClassificationRejection(root, events, stage); message != "" {
			session.Result = publicSessionText(message, key, operation.SessionText)
		}
	}

	data, err := json.Marshal(session)
	if len(data) > operation.MaxSessionBytes && len(session.Patches) > 0 {
		session.Patches = nil
		data, err = json.Marshal(session)
	}

	if err != nil {
		return err
	}

	return r.write(input.EvidenceName+name, operation.PublicEvidenceSession, input.Iteration, data)
}

func (r Result) description() string {
	var lines []string
	if r.Disposition != "" {
		lines = append(lines, fmt.Sprintf("%s (confidence %g)", r.Disposition, r.Confidence))
	}

	lines = append(lines, r.PRTitle)
	for _, text := range []string{r.IssueSummary, r.Summary, r.HowToTest} {
		if text != "" {
			lines = append(lines, text)
		}
	}

	lines = append(lines, r.Evidence...)
	for _, commit := range r.Commits {
		lines = append(lines, commit.Subject, commit.Body, strings.Join(commit.Paths, ", "))
	}

	lines = append(lines, r.Verification...)

	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func publicSessionText(text string, key []byte, redact func(string) string) string {
	if len(key) > 0 && strings.Contains(text, string(key)) {
		return "[content withheld]"
	}

	text = redact(text)
	if len(key) > 0 && strings.Contains(text, string(key)) {
		return "[content withheld]"
	}

	return text
}

type sessionActivity struct {
	text       string
	cost       *float64
	patches    []operation.SessionPatch
	retryStage string // The terminal format-retry marker appended by the entrypoint.
}

func readSession(root *os.Root, name string, key []byte, includeFinal bool) sessionActivity {
	const unavailable = "Session transcript unavailable."

	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return sessionActivity{text: unavailable}
	}

	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return sessionActivity{text: unavailable}
	}

	return sessionEvents(file, key, includeFinal)
}

type streamEvent struct {
	Type string
	Code int
	Part struct {
		ID, Tool, MessageID, Text string
		State                     struct {
			Status   string
			Input    json.RawMessage
			Metadata json.RawMessage
		}
		Cost *float64
	}
}

// Step IDs can recur when OpenCode reconciles its final state.
type stepCosts struct {
	seen       map[string]bool
	open       map[string]bool
	sum        float64
	incomplete bool
}

func (c *stepCosts) observe(e streamEvent) {
	if e.Type == "step_start" && e.Part.MessageID != "" {
		c.open[e.Part.MessageID] = true
	}

	if e.Type != "step_finish" || c.seen[e.Part.ID] {
		return
	}

	c.seen[e.Part.ID] = true
	delete(c.open, e.Part.MessageID)

	if e.Part.Cost == nil || *e.Part.Cost < 0 || e.Part.ID == "" {
		c.incomplete = true

		return
	}

	c.sum += *e.Part.Cost
}

func sessionEvents(reader io.Reader, key []byte, includeFinal bool) sessionActivity {
	const budget = 64 << 20

	limited := &io.LimitedReader{R: reader, N: budget}
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 4096), 8<<20)

	var transcript sessionTranscript

	cost := stepCosts{seen: map[string]bool{}, open: map[string]bool{}}

	for scanner.Scan() {
		var event streamEvent

		if len(bytes.TrimSpace(scanner.Bytes())) == 0 {
			continue
		}

		transcript.retryStage = ""

		if json.Unmarshal(scanner.Bytes(), &event) != nil {
			cost.incomplete = true

			continue
		}

		if event.Type == "snapforge_format_retry" || event.Type == "snapforge_classification_retry" {
			transcript.retryStage = classifierRetryStage(event.Code)
		}

		cost.observe(event)

		transcript.observe(event, key)
	}

	if includeFinal {
		transcript.commitText()
	}

	if scanner.Err() != nil || limited.N == 0 {
		cost.incomplete = true
		transcript.retryStage = ""

		transcript.WriteString("\n[remaining events unavailable]")
	}

	text := publicSessionText(transcript.String(), key, operation.TranscriptText)
	if text == "" {
		text = "No public messages or tool calls recorded."
	}

	activity := sessionActivity{
		text: text, retryStage: transcript.retryStage,
		patches: operation.RecordedPatches(transcript.String(), text, transcript.patches),
	}
	if !cost.incomplete && len(cost.seen) > 0 && len(cost.open) == 0 && !math.IsInf(cost.sum, 0) {
		activity.cost = &cost.sum
	}

	return activity
}

type sessionTranscript struct {
	strings.Builder
	pending     strings.Builder
	previous    string
	detailBytes int
	messageID   string
	retryStage  string
	toolCount   int
	patchBytes  int
	patches     []operation.SessionPatch
}

func (t *sessionTranscript) commitText() {
	t.WriteString(t.pending.String())
	t.pending.Reset()
	t.previous = ""
}

func (t *sessionTranscript) observe(event streamEvent, key []byte) {
	// Only the terminal assistant message can be a rejected answer. A new
	// provider message closes earlier commentary even if neither used a tool.
	if event.Type == "text" && strings.TrimSpace(event.Part.Text) != "" && event.Part.MessageID != "" {
		if t.messageID != "" && t.messageID != event.Part.MessageID {
			t.commitText()
		}

		t.messageID = event.Part.MessageID
	}

	switch event.Type {
	case "text":
		if t.Len()+t.pending.Len() < operation.MaxSessionBytes {
			t.previous = event.appendMessage(&t.pending, t.previous)
		}

		return
	case "tool_use":
		t.commitText()
	case "snapforge_classification_retry", "snapforge_format_retry":
		// The marker closes a rejected answer. Keep earlier commentary and tools.
		t.pending.Reset()
		t.previous = ""
	}

	if t.Len() < operation.MaxSessionBytes {
		event.appendActivity(t, key)
	}
}

func (e streamEvent) appendMessage(pending *strings.Builder, previous string) string {
	if e.Part.Text == "" {
		return previous
	}

	// The CLI emits a separate part for each text block. Older streams only
	// identify the message and may deliver its text in chunks.
	id := e.Part.ID
	if id == "" {
		id = e.Part.MessageID
	}

	if previous == "" || id != previous {
		pending.WriteString("\nAssistant: ")
	}

	pending.WriteString(strings.ReplaceAll(e.Part.Text, "\n", "\n\t"))

	return id
}

func (e streamEvent) appendActivity(transcript *sessionTranscript, key []byte) {
	switch e.Type {
	case "tool_use":
		transcript.WriteString("\nTool: " + toolLabel(e.Part.Tool, e.Part.State.Status))
		transcript.toolCount++
		transcript.recordPatches(e, key)

		if transcript.detailBytes < operation.MaxToolDetailBytes {
			transcript.appendDetail(e.toolDetail(key))
		}
	case "snapforge_classification_retry", "snapforge_format_retry":
		reasons := map[int]string{67: "missing classifier answer", 68: "invalid classifier JSON", 69: "invalid classifier fields", 72: "missing repair result"}
		if reason := reasons[e.Code]; reason != "" {
			transcript.WriteString("\nRetry after " + reason + ".")
		}
	}
}

func (t *sessionTranscript) appendDetail(detail string) {
	size := len(detail) + 2
	if detail != "" && size <= operation.MaxToolDetailBytes-t.detailBytes {
		t.WriteString("\n\t")
		t.WriteString(detail)
		t.detailBytes += size
	}
}

func toolLabel(tool, status string) string {
	switch tool {
	case "read", "glob", "grep", "bash", "shell", "edit", "write", "patch", "apply_patch", "webfetch", "websearch", "task", "subagent", "todowrite":
	default:
		tool = "other"
	}

	switch status {
	case "pending", "running", "completed", "error":
	default:
		status = "observed"
	}

	return tool + " " + status
}
