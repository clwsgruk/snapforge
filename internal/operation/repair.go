package operation

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const (
	// RepairCandidateSchemaVersion identifies the validated candidate manifest
	// consumed by the trusted staging job.
	RepairCandidateSchemaVersion = "snapforge-repair-candidate-v1"
	// RepairCandidateManifestPath is the manifest's fixed path in the candidate ZIP.
	RepairCandidateManifestPath = "candidate.json"
	// RepairCandidatePatchPath is the binary-capable Git patch's fixed path in
	// the candidate ZIP.
	RepairCandidatePatchPath = "candidate.patch"
	// MaxRepairCandidateBytes bounds an encoded candidate manifest.
	MaxRepairCandidateBytes = 1 << 20
)

var (
	// ErrInvalidRepairCandidate reports a candidate that violates the staging
	// contract. Staging must reject the whole bundle on any violation.
	ErrInvalidRepairCandidate = errors.New("invalid repair candidate")

	errRepairCandidateEmpty    = errors.New("repair candidate is empty")
	errRepairCandidateTooLarge = errors.New("repair candidate exceeds the size limit")
	errRepairCandidateTrailing = errors.New("repair candidate must contain one JSON value")
)

// RepairCandidate binds one validated patch to its source base, exact Git tree,
// native snap, commit plan and redacted validation evidence. The candidate ZIP
// contains RepairCandidateManifestPath, RepairCandidatePatchPath and only the
// redacted command logs named by Validators. Agent transcripts are never part
// of this public bundle.
type RepairCandidate struct {
	SchemaVersion   string                    `json:"schema_version"`
	OperationID     string                    `json:"operation_id"`
	Run             Run                       `json:"run"`
	RepairIteration int                       `json:"repair_iteration"`
	Repository      string                    `json:"repository"`
	FindingID       string                    `json:"finding_id"`
	BaseSHA         string                    `json:"base_sha"`
	FailedHeadSHA   string                    `json:"failed_head_sha,omitempty"`
	WorkflowPath    string                    `json:"workflow_path,omitempty"`
	PatchDigest     string                    `json:"patch_digest"`
	TreeSHA         string                    `json:"tree_sha"`
	SnapDigest      string                    `json:"snap_digest"`
	PRTitle         string                    `json:"pr_title"`
	Summary         string                    `json:"summary"`
	IssueSummary    string                    `json:"issue_summary,omitempty"`
	HowToTest       string                    `json:"how_to_test,omitempty"`
	Commits         []RepairCommit            `json:"commits"`
	Agent           RepairAgentStats          `json:"agent"`
	Validators      []RepairValidatorEvidence `json:"validators"`
}

// RepairCommit is one logical change for trusted staging to create. Every
// changed repository-relative path occurs in exactly one commit.
type RepairCommit struct {
	Subject string   `json:"subject"`
	Body    string   `json:"body"`
	Paths   []string `json:"paths"`
}

// RepairAgentStats records model usage without prices. Tokens and runner time
// describe only the attempt that produced this validated candidate.
type RepairAgentStats struct {
	Model         string `json:"model"`
	InputTokens   int64  `json:"input_tokens"`
	OutputTokens  int64  `json:"output_tokens"`
	RunnerSeconds int64  `json:"runner_seconds"`
}

// RepairValidatorEvidence is the public, redacted result of one required
// parity validator. A validated candidate contains only Status "passed".
type RepairValidatorEvidence struct {
	ValidatorID              string                  `json:"validator_id"`
	Status                   string                  `json:"status"`
	Diagnostic               string                  `json:"diagnostic,omitempty"`
	Architecture             string                  `json:"architecture"`
	Commands                 []RepairCommandEvidence `json:"commands"`
	UnvalidatedArchitectures []string                `json:"unvalidated_architectures"`
}

// RepairCommandEvidence binds one command outcome to a redacted log in the
// candidate ZIP. LogPath is always beneath evidence/ and LogDigest covers the
// redacted bytes, not the original runner log.
type RepairCommandEvidence struct {
	Name       string `json:"name"`
	ExitCode   int    `json:"exit_code"`
	DurationMS int64  `json:"duration_ms"`
	LogPath    string `json:"log_path"`
	LogDigest  string `json:"log_digest"`
}

// DecodeRepairCandidate strictly decodes and validates one candidate manifest.
func DecodeRepairCandidate(data []byte) (RepairCandidate, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return RepairCandidate{}, errRepairCandidateEmpty
	}

	if len(data) > MaxRepairCandidateBytes {
		return RepairCandidate{}, errRepairCandidateTooLarge
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var candidate RepairCandidate
	if err := decoder.Decode(&candidate); err != nil {
		return RepairCandidate{}, fmt.Errorf("%w: decode: %w", ErrInvalidRepairCandidate, err)
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return RepairCandidate{}, errRepairCandidateTrailing
	}

	if err := candidate.Validate(); err != nil {
		return RepairCandidate{}, err
	}

	return candidate, nil
}

// Encode validates and encodes a candidate manifest with stable struct field
// order and a trailing newline.
func (c RepairCandidate) Encode() ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}

	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode repair candidate: %w", err)
	}

	data = append(data, '\n')
	if len(data) > MaxRepairCandidateBytes {
		return nil, fmt.Errorf("%w: %w", ErrInvalidRepairCandidate, errRepairCandidateTooLarge)
	}

	return data, nil
}
