package repair

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/clwsgruk/snapforge/internal/operation"
)

var (
	errNoRepairStager = errors.New("trusted repair stager is unavailable")
	// ErrStagingObsolete indicates that authorization changed before a target write.
	ErrStagingObsolete = errors.New("repair finding or candidate is no longer eligible for staging")
)

// Stager stages one verified tree and commit plan in the target's fork.
type Stager interface {
	Stage(context.Context, StageInput) (StageResult, error)
}

// stageRepair stages the verified bundle only after publication and scope checks.
func stageRepair(ctx context.Context, stager Stager, bundle operation.CandidateBundle, workRoot string, canWrite bool, beforeWrite func(context.Context) error) (*operation.StagedProposal, operation.Outcome, string, error) {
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
	if err := os.WriteFile(patchPath, bundle.Members[operation.RepairCandidatePatchPath], 0o600); err != nil {
		return nil, "", "", fmt.Errorf("write verified staging patch: %w", err)
	}

	candidate := bundle.Manifest

	staged, err := stager.Stage(ctx, StageInput{
		Repository: candidate.Repository, PatchPath: patchPath, FindingID: candidate.FindingID,
		Commits: candidate.Commits, BaseSHA: candidate.BaseSHA, ExpectedTreeSHA: candidate.TreeSHA, BeforeWrite: beforeWrite,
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
