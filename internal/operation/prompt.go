package operation

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"unicode/utf8"
)

// AgentPurpose identifies the requested maintenance task.
type AgentPurpose string

// AgentTask is the compact, durable input to an agent delegation.
type AgentTask struct {
	ExecutionID    string         `json:"execution_id"`
	Purpose        AgentPurpose   `json:"purpose"`
	Repository     string         `json:"repository"`
	RepositoryRef  string         `json:"repository_ref"`
	BaseSHA        string         `json:"base_sha"`
	FailedHeadSHA  string         `json:"failed_head_sha,omitempty"`
	ContextRef     string         `json:"context_ref"`
	Context        []string       `json:"context,omitempty"`
	Guidance       string         `json:"guidance,omitempty"`
	OutputContract string         `json:"output_contract"`
	Feedback       *AgentFeedback `json:"feedback,omitempty"`
}

// AgentFeedback carries the preceding complete candidate and bounded validator
// diagnostics into a new attempt. PatchPath is host-only and is copied to
// /output/previous.patch; the provider cannot nominate a host path.
type AgentFeedback struct {
	PatchPath   string   `json:"-"`
	Diagnostics []string `json:"diagnostics"`
}

// LegacyResultContract identifies the original schema used by older agent clients.
const LegacyResultContract = "maintenance-agent-result-v1"

// ValidResultContract reports whether both the host and container accept this version.
func ValidResultContract(contract string) bool {
	return contract == ResultContract || contract == LegacyResultContract
}

// PromptSchemaSeparator separates the policy from the pinned result schema.
const PromptSchemaSeparator = "\n\nRESULT JSON SCHEMA:\n"

// PromptTaskSeparator separates the user instructions from the canonical task JSON.
const PromptTaskSeparator = "\nTASK JSON:\n"

// MaxPublicPromptBytes bounds a rendered system and user message in durable evidence.
const MaxPublicPromptBytes = 256 << 10

// OmittedPromptTask explicitly marks an unsafe or oversized task in a public prompt copy.
const OmittedPromptTask = `{"omitted":"Task exceeded public evidence bounds or contained private key material."}`

var privateKeyDelimiter = regexp.MustCompile(`-----(BEGIN|END) [A-Z ]*PRIVATE KEY-----|\[redacted private key\]`)

// PublicJSON redacts each variable before escaping it. A private key can span
// several log lines or feedback entries, so withhold the entire task in that case.
func (t AgentTask) PublicJSON() ([]byte, error) {
	original, err := json.Marshal(t)
	if err != nil {
		return nil, err
	}

	if privateKeyDelimiter.Match(original) {
		return []byte(OmittedPromptTask), nil
	}

	t.ExecutionID = Diagnostic(t.ExecutionID)
	t.Purpose = AgentPurpose(Diagnostic(string(t.Purpose)))
	t.Repository = Diagnostic(t.Repository)
	t.RepositoryRef = Diagnostic(t.RepositoryRef)
	t.BaseSHA = Diagnostic(t.BaseSHA)
	t.FailedHeadSHA = Diagnostic(t.FailedHeadSHA)
	t.ContextRef = Diagnostic(t.ContextRef)
	t.OutputContract = Diagnostic(t.OutputContract)
	t.Guidance = Diagnostic(t.Guidance)

	t.Context = redactedPromptLines(t.Context)
	if t.Feedback != nil {
		t.Feedback = &AgentFeedback{Diagnostics: redactedPromptLines(t.Feedback.Diagnostics)}
	}

	return json.Marshal(t)
}

func redactedPromptLines(lines []string) []string {
	lines = slices.Clone(lines)
	for i, line := range lines {
		lines[i] = Diagnostic(line)
	}

	return lines
}

// PublicPromptSafe checks complete instructions and independently decodes and
// redacts the task. Canonical encoding excludes duplicate and unknown fields.
func PublicPromptSafe(data []byte) bool {
	if len(data) > MaxPublicPromptBytes || !utf8.Valid(data) {
		return false
	}

	header, body, found := bytes.Cut(data, []byte(PromptTaskSeparator))
	if !found || len(header) == 0 || diagnosticPass(string(header), MaxPublicPromptBytes) != string(header) {
		return false
	}

	if string(body) == OmittedPromptTask {
		return true
	}

	var task AgentTask
	if err := json.Unmarshal(body, &task); err != nil {
		return false
	}

	safe, err := task.PublicJSON()

	return err == nil && bytes.Equal(body, safe)
}
