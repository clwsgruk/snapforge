package agent

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

// EvidenceRecorder writes public files outside both mounts. Each worker invokes
// its agent sequentially. Classification includes the accumulated refs in its envelope.
type EvidenceRecorder struct {
	Directory string
	Files     []operation.PublicEvidenceRef
}

var errInvalidAgentEvidence = errors.New("agent evidence failed public content checks")

func (r *EvidenceRecorder) prompt(input RunInput, messages agentMessages) error {
	if len(r.Files)+2 > operation.MaxPublicEvidenceFiles {
		return &stageFailure{stage: "agent-evidence-limit", cause: operation.ErrInvalid}
	}

	if slices.ContainsFunc(r.Files, func(ref operation.PublicEvidenceRef) bool { return ref.Name == input.EvidenceName+"-prompt.txt" }) {
		return &stageFailure{stage: "agent-duplicate-attempt", cause: operation.ErrInvalid}
	}

	key, err := providerCredential(input.Profile.credentialPath)
	if err != nil {
		return err
	}

	data, err := messages.publicPrompt(input.Task, key)
	if err != nil {
		return err
	}

	return r.write(input.EvidenceName+"-prompt.txt", operation.PublicEvidencePrompt, input.Iteration, data)
}

func (r *EvidenceRecorder) write(name, kind string, round int, data []byte) error {
	ref := operation.PublicEvidenceRef{Name: name, Kind: kind, Iteration: round, Size: len(data), Digest: operation.PayloadDigest(data)}
	if err := ref.Validate(); err != nil {
		return err
	}

	if !ref.SafeContent(data) {
		return errInvalidAgentEvidence
	}

	if err := workerprocess.WriteFile(filepath.Join(r.Directory, name), data); err != nil {
		return err
	}

	r.Files = append(r.Files, ref)

	return nil
}

func (r *EvidenceRecorder) activity(input RunInput, model, provider string, result Result, runErr error, elapsed time.Duration) error {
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

	message := fmt.Sprintf("Model: %s\nStatus: %s\nRunner seconds: %d\nInput tokens: %d\nOutput tokens: %d",
		model, status, int64(elapsed.Seconds()), result.InputTokens, result.OutputTokens)

	return r.write(input.EvidenceName+"-activity.log", operation.PublicEvidenceLog, input.Iteration,
		[]byte(operation.Diagnostic(message+"\n"+toolActivity(provider))))
}

// Only fixed tool and status labels cross the provider boundary. Event text,
// arguments, results, errors and reasoning remain in the private workspace.
func toolActivity(directory string) string {
	const unavailable = "Tool activity unavailable."

	root, err := os.OpenRoot(directory)
	if err != nil {
		return unavailable
	}

	defer func() { _ = root.Close() }()

	file, err := root.OpenFile("transcript.jsonl", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return unavailable
	}

	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return unavailable
	}

	return toolEvents(file)
}

func toolEvents(reader io.Reader) string {
	const budget = 16 << 20

	limited := &io.LimitedReader{R: reader, N: budget}
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 4096), 1<<20)

	var output strings.Builder

	for scanner.Scan() {
		entry := toolLabel(scanner.Bytes())
		if entry != "" {
			fmt.Fprintln(&output, entry)
		}

		if output.Len() >= 1500 {
			return output.String() + "[further activity omitted]"
		}
	}

	if scanner.Err() != nil || limited.N == 0 {
		return output.String() + "[further activity omitted]"
	}

	if output.Len() == 0 {
		return "No tool calls recorded."
	}

	return output.String()
}

func toolLabel(line []byte) string {
	var event struct {
		Type string
		Code int
		Part struct {
			Tool  string
			State struct{ Status string }
		}
	}
	if json.Unmarshal(line, &event) != nil {
		return ""
	}

	if event.Type == "snapforge_classification_retry" {
		switch event.Code {
		case 67:
			return "Retry after missing classifier answer."
		case 68:
			return "Retry after invalid classifier JSON."
		case 69:
			return "Retry after invalid classifier fields."
		}
	}

	if event.Type != "tool_use" {
		return ""
	}

	tool := event.Part.Tool
	switch tool {
	case "read", "glob", "grep", "bash", "shell", "edit", "write", "apply_patch", "webfetch", "websearch", "task", "subagent", "todowrite":
	default:
		tool = "other"
	}

	status := event.Part.State.Status
	switch status {
	case "pending", "running", "completed", "error":
	default:
		status = "observed"
	}

	return tool + " " + status
}
