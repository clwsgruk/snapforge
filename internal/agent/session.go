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

func (r *EvidenceRecorder) sessions(input RunInput, model, directory string, result Result, runErr error) error {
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

	final := operation.AgentSession{Model: model, Status: status, Result: publicSessionText(result.description(), key)}

	first := final
	retry := false

	if input.Task.Purpose == Classify {
		_, err := root.Lstat("retry-events.jsonl")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}

		retry = err == nil
		if retry {
			first.Status, first.Result = "retried", "The classifier answer required a format retry."
		}
	}

	save := func(name, events string, session operation.AgentSession, includeText bool) error {
		session.Transcript, session.CostUSD = readSession(root, events, key, includeText)

		data, err := json.Marshal(session)
		if err != nil {
			return err
		}

		return r.write(input.EvidenceName+name, operation.PublicEvidenceSession, input.Iteration, data)
	}
	if err := save("-session.json", "transcript.jsonl", first, !retry && runErr == nil); err != nil {
		return err
	}

	if retry {
		return save("-retry-session.json", "retry-events.jsonl", final, runErr == nil)
	}

	return nil
}

func (r Result) description() string {
	var lines []string
	if r.Disposition != "" {
		lines = append(lines, fmt.Sprintf("%s (confidence %g)", r.Disposition, r.Confidence))
	}

	lines = append(lines, r.PRTitle, r.Summary)

	lines = append(lines, r.Evidence...)
	for _, commit := range r.Commits {
		lines = append(lines, commit.Subject, commit.Body, strings.Join(commit.Paths, ", "))
	}

	lines = append(lines, r.Verification...)

	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func publicSessionText(text string, key []byte) string {
	if len(key) > 0 && strings.Contains(text, string(key)) {
		return "[content withheld]"
	}

	text = operation.SessionText(text)
	if len(key) > 0 && strings.Contains(text, string(key)) {
		return "[content withheld]"
	}

	return text
}

func readSession(root *os.Root, name string, key []byte, includeText bool) (string, *float64) {
	const unavailable = "Session transcript unavailable."

	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return unavailable, nil
	}

	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return unavailable, nil
	}

	return sessionEvents(file, key, includeText)
}

type streamEvent struct {
	Type string
	Code int
	Part struct {
		ID, Tool, MessageID, Text string
		State                     struct{ Status string }
		Cost                      *float64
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

func sessionEvents(reader io.Reader, key []byte, includeText bool) (string, *float64) {
	const budget = 64 << 20

	limited := &io.LimitedReader{R: reader, N: budget}
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 4096), 8<<20)

	var (
		transcript      strings.Builder
		previousMessage string
	)

	cost := stepCosts{seen: map[string]bool{}, open: map[string]bool{}}

	for scanner.Scan() {
		var event streamEvent

		if len(bytes.TrimSpace(scanner.Bytes())) == 0 {
			continue
		}

		if json.Unmarshal(scanner.Bytes(), &event) != nil {
			cost.incomplete = true

			continue
		}

		cost.observe(event)

		if transcript.Len() < operation.MaxSessionBytes {
			previousMessage = event.appendText(&transcript, previousMessage, includeText)
		}
	}

	if scanner.Err() != nil || limited.N == 0 {
		cost.incomplete = true

		transcript.WriteString("\n[remaining events unavailable]")
	}

	text := publicSessionText(transcript.String(), key)
	if text == "" {
		text = "No public messages or tool calls recorded."
	}

	if cost.incomplete || len(cost.seen) == 0 || len(cost.open) > 0 || math.IsInf(cost.sum, 0) {
		return text, nil
	}

	return text, &cost.sum
}

func (e streamEvent) appendText(transcript *strings.Builder, previous string, includeText bool) string {
	switch e.Type {
	case "text":
		if !includeText {
			return previous
		}

		if previous == "" || e.Part.MessageID != previous {
			transcript.WriteString("\nAssistant: ")
		}

		transcript.WriteString(e.Part.Text)

		return e.Part.MessageID
	case "tool_use":
		fmt.Fprintf(transcript, "\nTool: %s", toolLabel(e.Part.Tool, e.Part.State.Status))
	case "snapforge_classification_retry":
		reasons := map[int]string{67: "missing classifier answer", 68: "invalid classifier JSON", 69: "invalid classifier fields"}
		if reason := reasons[e.Code]; reason != "" {
			fmt.Fprintf(transcript, "\nRetry after %s.", reason)
		}
	default:
		return previous
	}

	return ""
}

func toolLabel(tool, status string) string {
	switch tool {
	case "read", "glob", "grep", "bash", "shell", "edit", "write", "apply_patch", "webfetch", "websearch", "task", "subagent", "todowrite":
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
