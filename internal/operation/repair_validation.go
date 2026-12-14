package operation

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	gitObjectID               = regexp.MustCompile(`^[0-9a-f]{40}$`)
	repairCommitSubject       = regexp.MustCompile(`^(feat|fix|refactor|perf|test|docs|build|ci|chore|revert|style)(\([a-zA-Z0-9._/-]+\))?!?: [^\s].*$`)
	repairEvidenceLog         = regexp.MustCompile(`^evidence/[a-z0-9][a-z0-9.-]{0,127}\.log$`)
	repairValidatorIdentifier = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)
)

// RequiredRepairValidators returns the ordered parity suite that every
// validated candidate must contain. The native build supplies the snap digest
// consumed by desktop-entry validation.
func RequiredRepairValidators() []string {
	return []string{"github-workflow", "snapcraft-architecture", "snapcraft-native-lxd", "desktop-entry"}
}

// Validate checks every binding trusted staging relies on. Archive producers
// must additionally verify that candidate.patch and every referenced log have
// the declared bytes and digests.
func (c RepairCandidate) Validate() error {
	var p candidateProblems

	p.check(c.SchemaVersion == RepairCandidateSchemaVersion, "schema_version %q is not %q", c.SchemaVersion, RepairCandidateSchemaVersion)
	p.check(identifier.MatchString(c.OperationID), "operation_id is invalid")
	p.check(repository.MatchString(c.Repository), "repository must be owner/name")
	p.check(identifier.MatchString(c.FindingID), "finding_id is invalid")
	p.check(RepairProducer(c.Run.Workflow), "run.workflow must be a repair producer")
	c.Run.validate((*problems)(&p), "run")
	p.check(c.RepairIteration >= 1 && c.RepairIteration <= MaxRepairIterations,
		"repair_iteration must be between 1 and %d", MaxRepairIterations)
	p.check(gitObjectID.MatchString(c.BaseSHA), "base_sha must be a lowercase Git commit ID")
	p.check(c.FailedHeadSHA == "" && c.WorkflowPath == "" || gitObjectID.MatchString(c.FailedHeadSHA) && ValidRepairWorkflowPath(c.WorkflowPath),
		"failed_head_sha and workflow_path must describe one observed workflow")
	p.check(gitObjectID.MatchString(c.TreeSHA), "tree_sha must be a lowercase Git tree ID")
	p.check(digest.MatchString(c.PatchDigest), "patch_digest must be sha256:<64 lowercase hex>")
	p.check(digest.MatchString(c.SnapDigest), "snap_digest must be sha256:<64 lowercase hex>")
	p.check(validRepairCommitSubject(c.PRTitle), "pr_title must be a Conventional Commit subject of at most 99 columns")
	p.check(c.Summary != "" && IsDiagnostic(c.Summary), "summary must be non-empty redacted, bounded text")
	p.check(IsDiagnostic(c.IssueSummary), "issue_summary must be redacted, bounded text")
	p.check(IsDiagnostic(c.HowToTest), "how_to_test must be redacted, bounded text")
	p.check(c.Agent.Model != "" && IsDiagnostic(c.Agent.Model), "agent.model must be redacted, bounded text")
	p.check(c.Agent.InputTokens >= 0 && c.Agent.OutputTokens >= 0 && c.Agent.RunnerSeconds >= 0,
		"agent token and runner counts must be non-negative")
	p.check(len(c.Commits) > 0 && len(c.Commits) <= 100, "commits must contain between 1 and 100 entries")

	changed := make(map[string]bool)

	for index, commit := range c.Commits {
		field := fmt.Sprintf("commits[%d]", index)
		p.check(validRepairCommitSubject(commit.Subject), "%s.subject must be a Conventional Commit subject of at most 99 columns", field)
		p.check(commit.Body != "" && IsDiagnostic(commit.Body), "%s.body must be non-empty redacted, bounded text", field)
		p.check(len(commit.Paths) > 0 && len(commit.Paths) <= 10_000, "%s.paths must contain between 1 and 10000 entries", field)

		for _, name := range commit.Paths {
			valid := name != "" && name != "." && !path.IsAbs(name) && path.Clean(name) == name &&
				!strings.HasPrefix(name, "../") && !strings.ContainsRune(name, '\x00') && IsDiagnostic(name)
			first, _, _ := strings.Cut(name, "/")
			p.check(valid && first != ".git" && !changed[name], "%s contains unsafe, duplicate or Git-metadata path %q", field, name)
			changed[name] = true
		}
	}

	required := RequiredRepairValidators()
	p.check(len(c.Validators) == len(required), "validators must contain exactly the %d parity checks", len(required))

	logPaths := make(map[string]bool)

	for index, validator := range c.Validators {
		field := fmt.Sprintf("validators[%d]", index)

		expected := ""
		if index < len(required) {
			expected = required[index]
		}

		p.check(validator.ValidatorID == expected && repairValidatorIdentifier.MatchString(validator.ValidatorID),
			"%s.validator_id must be %q in parity order", field, expected)
		p.check(validator.Status == "passed", "%s.status must be passed", field)
		p.check(IsDiagnostic(validator.Diagnostic), "%s.diagnostic must be redacted, bounded text", field)
		p.check(validator.Architecture == "amd64", "%s.architecture must be amd64", field)
		p.check(len(validator.Commands) <= 64, "%s.commands exceeds 64 entries", field)
		p.check(validator.ValidatorID == "snapcraft-architecture" || validator.ValidatorID == "github-workflow" || len(validator.Commands) > 0,
			"%s.commands is required for native and desktop validation", field)
		p.check(len(validator.UnvalidatedArchitectures) <= 64, "%s has too many unvalidated architectures", field)

		for _, architecture := range validator.UnvalidatedArchitectures {
			p.check(architecture != "" && IsDiagnostic(architecture), "%s.unvalidated_architectures contains invalid text", field)
		}

		for commandIndex, command := range validator.Commands {
			commandField := fmt.Sprintf("%s.commands[%d]", field, commandIndex)
			p.check(command.Name != "" && IsDiagnostic(command.Name), "%s.name must be redacted, bounded text", commandField)
			p.check(command.ExitCode == 0 || commandIndex == 0 && recoveredPack(validator),
				"%s.exit_code must be zero or followed by a successful native pack recovery", commandField)
			p.check(command.DurationMS >= 0, "%s.duration_ms must be non-negative", commandField)
			p.check(repairEvidenceLog.MatchString(command.LogPath) && path.Clean(command.LogPath) == command.LogPath &&
				IsDiagnostic(command.LogPath) && !logPaths[command.LogPath], "%s.log_path must be a unique evidence/*.log path", commandField)
			p.check(digest.MatchString(command.LogDigest), "%s.log_digest must be sha256:<64 lowercase hex>", commandField)
			logPaths[command.LogPath] = true
		}
	}

	encoded, err := json.Marshal(c)
	p.check(err == nil && len(encoded) <= MaxRepairCandidateBytes, "candidate must encode to at most %d bytes", MaxRepairCandidateBytes)

	return p.err()
}

// ValidRepairWorkflowPath reports whether name is a repository-relative GitHub
// Actions workflow filename suitable for the parity validators.
func ValidRepairWorkflowPath(name string) bool {
	return path.Dir(name) == ".github/workflows" && path.Clean(name) == name && IsDiagnostic(name) &&
		(path.Ext(name) == ".yml" || path.Ext(name) == ".yaml")
}

func recoveredPack(validator RepairValidatorEvidence) bool {
	if validator.ValidatorID != "snapcraft-native-lxd" || len(validator.Commands) < 3 {
		return false
	}

	pack, clean, retry := validator.Commands[0], validator.Commands[1], validator.Commands[2]

	return pack.Name == "snapcraft pack --use-lxd" && pack.ExitCode > 0 &&
		clean.Name == "snapcraft clean --use-lxd" && clean.ExitCode == 0 &&
		retry.Name == "snapcraft pack --use-lxd (retry)" && retry.ExitCode == 0
}

// ValidateForEnvelope binds the manifest and its exact candidate ZIP digest to
// an explicitly validated repair envelope. The caller must still hash the ZIP,
// verify its member digests and reproduce the declared tree before staging.
func (c RepairCandidate) ValidateForEnvelope(envelope Envelope, bundleDigest string) error {
	if err := c.Validate(); err != nil {
		return err
	}

	var p candidateProblems
	p.check(envelope.EligibleForStaging(), "envelope is not an eligible validated repair")
	p.check(envelope.OperationID == c.OperationID, "operation_id does not match the envelope")
	p.check(envelope.Run != nil && *envelope.Run == c.Run, "run does not match the envelope")
	p.check(envelope.RepairIteration == c.RepairIteration, "repair_iteration does not match the envelope")
	p.check(envelope.Subject.Repository == c.Repository && envelope.Subject.FindingID == c.FindingID,
		"repository or finding_id does not match the envelope")
	p.check(digest.MatchString(bundleDigest), "bundle digest must be sha256:<64 lowercase hex>")

	found := false

	for _, evidence := range envelope.Evidence {
		if evidence.Kind == "repair-candidate" && evidence.Digest == bundleDigest &&
			envelope.Run != nil && evidence.RunID == envelope.Run.ID && evidence.RunAttempt == envelope.Run.Attempt {
			found = true
		}
	}

	p.check(found, "envelope has no repair-candidate evidence for this exact bundle")

	if envelope.Run != nil {
		p.check(c.Run.Repository == envelope.Run.Repository, "controller run repository does not match")
	}

	return p.err()
}

func validRepairCommitSubject(subject string) bool {
	return IsDiagnostic(subject) && !strings.ContainsAny(subject, "\r\n\t") &&
		utf8.RuneCountInString(subject) <= 99 && repairCommitSubject.MatchString(subject)
}

type candidateProblems []string

func (p *candidateProblems) check(ok bool, format string, args ...any) {
	if !ok {
		*p = append(*p, fmt.Sprintf(format, args...))
	}
}

func (p candidateProblems) err() error {
	if len(p) == 0 {
		return nil
	}

	return fmt.Errorf("%w: %s", ErrInvalidRepairCandidate, strings.Join(p, "; "))
}
