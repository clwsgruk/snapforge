package remediation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/operation"
)

var (
	errStageBeforeValidation = errors.New("repair staging requires a validated candidate")
	errNoRepairStager        = errors.New("trusted repair stager is unavailable")
	// ErrStagingObsolete indicates that authorization changed before a target write.
	ErrStagingObsolete = errors.New("repair finding or candidate is no longer eligible for staging")
)

// RepairStager stages one verified tree and commit plan in the target's fork.
type RepairStager interface {
	Stage(context.Context, StageInput) (StageResult, error)
}

// StageRepair verifies a validated envelope's complete candidate archive
// before consulting the write gate. The caller must verify the envelope
// against the durable validation event first.
func StageRepair(ctx context.Context, stager RepairStager, validated operation.Envelope, archive, workRoot string, canWrite bool, beforeWrite func(context.Context) error) (*operation.StagedProposal, operation.Outcome, string, error) {
	if !validated.EligibleForStaging() {
		return nil, "", "", errStageBeforeValidation
	}

	candidate, patch, err := VerifyRepairCandidateBundle(archive, validated)
	if err != nil {
		return nil, operation.OutcomeWorkerError, "Staging candidate evidence did not match the published validation", nil
	}

	if !canWrite {
		return nil, operation.OutcomeSkippedNoWriteCredential, "Target write credential is absent", nil
	}

	if stager == nil {
		return nil, "", "", errNoRepairStager
	}

	if err := os.MkdirAll(workRoot, 0o700); err != nil {
		return nil, "", "", fmt.Errorf("create staging workspace root: %w", err)
	}

	temporary, err := os.MkdirTemp(workRoot, "candidate-")
	if err != nil {
		return nil, "", "", fmt.Errorf("create staging candidate workspace: %w", err)
	}
	defer func() { _ = os.RemoveAll(temporary) }() // The exact patch remains in its immutable artifact.

	patchPath := filepath.Join(temporary, "candidate.patch")
	if err := os.WriteFile(patchPath, patch, 0o600); err != nil {
		return nil, "", "", fmt.Errorf("write verified staging patch: %w", err)
	}

	commits := make([]agent.Commit, len(candidate.Commits))
	for index, item := range candidate.Commits {
		commits[index] = agent.Commit(item)
	}

	staged, err := stager.Stage(ctx, StageInput{
		Repository: candidate.Repository, PatchPath: patchPath, FindingID: candidate.FindingID, Summary: candidate.PRTitle,
		Commits: commits, BaseSHA: candidate.BaseSHA, ExpectedTreeSHA: candidate.TreeSHA, BeforeWrite: beforeWrite,
	})
	if errors.Is(err, ErrStagingObsolete) {
		return nil, operation.OutcomeWorkerError, "The finding or its validation evidence is no longer eligible for staging", nil
	}

	if errors.Is(err, errChangedTargetBranch) {
		return nil, operation.OutcomeWorkerError, "Target default branch advanced after validation", nil
	}

	if err != nil {
		return nil, operation.OutcomeWorkerError, "The validated candidate could not be staged on its fork", nil
	}

	return &operation.StagedProposal{
		BaseSHA: candidate.BaseSHA, TreeSHA: candidate.TreeSHA, PatchDigest: candidate.PatchDigest, PRTitle: candidate.PRTitle,
		StagingRepository: staged.Repository, StagingBranch: staged.Branch, StagingCommitSHA: staged.CommitSHA,
	}, operation.OutcomeStaged, "Validated candidate staged for operator review", nil
}
