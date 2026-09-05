package maintenance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/clwsgruk/snapcrafters-monitor/internal/artifact"
	"github.com/clwsgruk/snapcrafters-monitor/internal/features/remediation"
)

// stageValidatedPatch gives authenticated Git a private copy of the exact stored
// patch. Runner output paths can change during validation or durable retries.
func (s *Service) stageValidatedPatch(ctx context.Context, input remediation.StageInput, patch artifact.Record) (remediation.StageResult, error) {
	source, _, err := s.artifacts.Open(ctx, patch.Reference)
	if err != nil {
		return remediation.StageResult{}, fmt.Errorf("open validated patch: %w", err)
	}
	defer func() { _ = source.Close() }() // The bounded copy completes before staging.
	privatePatch, err := os.CreateTemp("", "snapforge-stage-*.patch")
	if err != nil {
		return remediation.StageResult{}, fmt.Errorf("create private staging patch: %w", err)
	}
	defer func() { _ = os.Remove(privatePatch.Name()) }() // Only this invocation's private patch is disposable.
	hash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(privatePatch, hash), io.LimitReader(source, (50<<20)+1))
	closeErr := privatePatch.Close()
	if err := errors.Join(copyErr, closeErr); err != nil {
		return remediation.StageResult{}, fmt.Errorf("copy validated patch: %w", err)
	}
	if written > 50<<20 || written != patch.Size || hex.EncodeToString(hash.Sum(nil)) != patch.SHA256 {
		return remediation.StageResult{}, errors.New("stored patch does not match validated artifact")
	}
	if !s.currentConfig().WritesEnabled {
		return remediation.StageResult{}, errors.New("GitHub writes are disabled")
	}
	input.PatchPath = privatePatch.Name()
	return s.stager.Stage(ctx, input)
}
