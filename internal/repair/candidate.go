package repair

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/validation"
)

var errInvalidCandidatePatch = errors.New("invalid candidate patch")

type candidateInput struct {
	Request     LoopRequest
	Iteration   int
	Agent       Result
	TreeSHA     string
	Changed     []string
	Patch       []byte
	PatchDigest string
	Results     []validation.Result
}

type candidateMember struct {
	name string
	data []byte
}

func createRepairCandidate(input candidateInput) (operation.RepairCandidate, error) {
	commits, err := repairCommitPlan(input)
	if err != nil {
		return operation.RepairCandidate{}, err
	}

	if err := checkCommitCoverage(commits, input.Changed); err != nil {
		return operation.RepairCandidate{}, err
	}

	if err := rejectCandidateCredentials(input.Patch); err != nil {
		return operation.RepairCandidate{}, err
	}

	validators, logs, err := repairEvidence(input.Results)
	if err != nil {
		return operation.RepairCandidate{}, err
	}

	prTitle := operation.Diagnostic(input.Agent.PRTitle)
	if prTitle == "" {
		name, err := repositoryName(input.Request.Finding.Repository)
		if err != nil {
			return operation.RepairCandidate{}, err
		}

		prTitle = "fix(" + name + "): repair source defect"
	}

	summary := operation.Diagnostic(input.Agent.Summary)
	if summary == "" {
		summary = operation.Diagnostic(input.Request.Classification.Summary)
	}

	if summary == "" {
		summary = operation.Diagnostic(input.Request.Finding.Summary)
	}

	snapDigest := ""

	for _, result := range input.Results {
		if result.ValidatorID == "snapcraft-native-lxd" {
			snapDigest = result.SnapDigest
		}
	}

	candidate := operation.RepairCandidate{
		SchemaVersion: operation.RepairCandidateSchemaVersion, OperationID: input.Request.OperationID,
		Run: input.Request.Run, RepairIteration: input.Iteration, Repository: input.Request.Finding.Repository,
		FindingID: input.Request.Finding.ID, BaseSHA: input.Request.BaseSHA, PatchDigest: input.PatchDigest,
		FailedHeadSHA: input.Request.FailedHeadSHA, WorkflowPath: input.Request.WorkflowPath,
		TreeSHA: input.TreeSHA, SnapDigest: snapDigest, PRTitle: prTitle, Summary: summary, Commits: commits,
		IssueSummary: operation.Diagnostic(input.Agent.IssueSummary), HowToTest: operation.Diagnostic(input.Agent.HowToTest),
		Agent: operation.RepairAgentStats{
			Model: operation.Diagnostic(input.Agent.Model), InputTokens: input.Agent.InputTokens,
			OutputTokens: input.Agent.OutputTokens, RunnerSeconds: input.Agent.RunnerSeconds,
		},
		Validators: validators,
	}

	manifest, err := candidate.Encode()
	if err != nil {
		return operation.RepairCandidate{}, err
	}

	members := []candidateMember{{name: operation.RepairCandidateManifestPath, data: manifest}, {name: operation.RepairCandidatePatchPath, data: input.Patch}}

	members = append(members, logs...)
	if err := writeCandidateArchive(input.Request.CandidatePath, members); err != nil {
		return operation.RepairCandidate{}, err
	}

	if err := verifyCandidateArchive(input.Request.CandidatePath, candidate); err != nil {
		return operation.RepairCandidate{}, err
	}

	return candidate, nil
}

func repairCommitPlan(input candidateInput) ([]operation.RepairCommit, error) {
	if len(input.Agent.Commits) == 0 {
		return nil, errIncompleteCommitPlan
	}

	commits := make([]operation.RepairCommit, 0, len(input.Agent.Commits))
	for _, planned := range input.Agent.Commits {
		body, err := wrapCommitBody(operation.Diagnostic(planned.Body))
		if err != nil {
			return nil, err
		}

		commit := operation.RepairCommit{
			Subject: operation.Diagnostic(planned.Subject), Body: body,
			Paths: make([]string, 0, len(planned.Paths)),
		}
		for _, name := range planned.Paths {
			if operation.Diagnostic(name) != name {
				return nil, fmt.Errorf("commit path requires redaction: %w", errInvalidCommitPath)
			}

			commit.Paths = append(commit.Paths, name)
		}

		commits = append(commits, commit)
	}

	return commits, nil
}

func checkCommitCoverage(commits []operation.RepairCommit, changed []string) error {
	planned := make(map[string]bool)

	for _, commit := range commits {
		for _, name := range commit.Paths {
			if planned[name] {
				return errIncompleteCommitPlan
			}

			planned[name] = true
		}
	}

	if len(planned) != len(changed) {
		return errIncompleteCommitPlan
	}

	for _, name := range changed {
		if !planned[name] {
			return errIncompleteCommitPlan
		}
	}

	return nil
}

func readCandidatePatch(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	data, readErr := io.ReadAll(io.LimitReader(file, operation.MaxPublicPatchBytes+1))

	closeErr := file.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return nil, err
	}

	if len(data) == 0 || len(data) > operation.MaxPublicPatchBytes {
		return nil, fmt.Errorf("%w: empty or exceeds 16 MiB", errInvalidCandidatePatch)
	}

	return data, nil
}

func rejectCandidateCredentials(patch []byte) error {
	for _, marker := range []string{"sk-or-v1-", "ghp_", "github_pat_", "-----BEGIN OPENSSH PRIVATE KEY-----", "-----BEGIN RSA PRIVATE KEY-----"} {
		if bytes.Contains(patch, []byte(marker)) {
			return fmt.Errorf("%w: contains a credential-shaped value", errInvalidCandidatePatch)
		}
	}

	return nil
}

func repairEvidence(results []validation.Result) ([]operation.RepairValidatorEvidence, []candidateMember, error) {
	validators := make([]operation.RepairValidatorEvidence, 0, len(results))
	members := []candidateMember{}

	for validatorIndex, result := range results {
		validator := operation.RepairValidatorEvidence{
			ValidatorID: result.ValidatorID, Status: result.Status, Diagnostic: operation.Diagnostic(result.Diagnostic),
			Architecture: result.Architecture, Commands: []operation.RepairCommandEvidence{},
			UnvalidatedArchitectures: result.UnvalidatedArchitectures,
		}

		for commandIndex, command := range result.Commands {
			log, err := readBoundedLog(command.LogPath)
			if err != nil {
				return nil, nil, fmt.Errorf("redact %s log: %w", command.Name, err)
			}

			name := fmt.Sprintf("evidence/validator-%02d-command-%02d.log", validatorIndex+1, commandIndex+1)

			data := []byte(log)
			if len(data) > 0 && !strings.HasSuffix(log, "\n") {
				data = append(data, '\n')
			}

			digest := sha256.Sum256(data)
			validator.Commands = append(validator.Commands, operation.RepairCommandEvidence{
				Name: operation.Diagnostic(command.Name), ExitCode: command.ExitCode, DurationMS: command.DurationMS,
				LogPath: name, LogDigest: "sha256:" + hex.EncodeToString(digest[:]),
			})
			members = append(members, candidateMember{name: name, data: data})
		}

		validators = append(validators, validator)
	}

	return validators, members, nil
}
