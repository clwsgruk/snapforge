package ledger

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

const maxDirectArtifactBytes = operation.MaxRepairCandidateZIPBytes + operation.MaxEnvelopeBytes + operation.MaxPublicEvidenceLogBytes*operation.MaxPublicEvidenceFiles + (operation.MaxPublicPromptBytes+2*operation.MaxSessionBytes)*operation.MaxRepairIterations + operation.MaxSupplementalPatchBytes*operation.MaxRepairIterations + 1<<20

type directResult struct {
	stagedCandidate  *operation.RepairCandidate
	monitorCompleted bool
	createdAt        time.Time
	event            operation.Envelope
	repositories     []operation.RepositoryScan
	scanEnvelope     []byte
	observations     []byte
	evidence         directEvidence
}

func readDirectArchive(data []byte, h databranch.ResultHandoff, run ActionsRun) (directResult, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return directResult{}, fmt.Errorf("%w: %w", errArtifactShape, err)
	}

	if len(archive.File) == 0 || len(archive.File) > operation.MaxScanRepositories+1 {
		return directResult{}, fmt.Errorf("%w: invalid member count", errArtifactShape)
	}

	files := make(map[string]*zip.File, len(archive.File))
	for _, file := range archive.File {
		if !file.Mode().IsRegular() || files[file.Name] != nil {
			return directResult{}, fmt.Errorf("%w: duplicate or nonregular member", errArtifactShape)
		}

		files[file.Name] = file
	}

	payload, err := readDirectMember(files["envelope.json"], operation.MaxEnvelopeBytes)
	if err != nil {
		return directResult{}, err
	}

	if operation.PayloadDigest(payload) != h.PayloadDigest {
		return directResult{}, fmt.Errorf("%w: exact payload digest mismatch", ErrArtifactBinding)
	}

	event, err := operation.Decode(payload)
	if err != nil {
		return directResult{}, fmt.Errorf("%w: decode trusted result: %w", ErrArtifactBinding, err)
	}

	event, err = bindDirectEnvelope(event, h, run)
	if err != nil {
		return directResult{}, err
	}

	delete(files, "envelope.json")

	if h.Phase == databranch.PhaseRepair || h.Phase == databranch.PhaseClassify {
		evidence, err := readDirectEvidence(event, files)

		return directResult{createdAt: run.CreatedAt, event: event, evidence: evidence}, err
	}

	if h.Phase == databranch.PhaseScan && event.ScanResult == nil {
		return directResult{}, fmt.Errorf("%w: scan publication requires a coverage manifest", ErrArtifactBinding)
	}

	if event.ScanResult == nil {
		if len(files) != 0 {
			return directResult{}, fmt.Errorf("%w: unexpected result members", errArtifactShape)
		}

		return directResult{createdAt: run.CreatedAt, event: event}, nil
	}

	if len(files) != len(event.ScanResult.Repositories) {
		return directResult{}, fmt.Errorf("%w: repository file count differs from scan manifest", errArtifactShape)
	}

	bundle, repos, err := databranch.PackScanObservations(event.ScanResult.Repositories, files)
	if err != nil {
		return directResult{}, fmt.Errorf("%w: %w", ErrArtifactBinding, err)
	}

	return directResult{createdAt: run.CreatedAt, event: event, scanEnvelope: payload, observations: bundle, repositories: repos}, nil
}

func readDirectMember(file *zip.File, limit int64) ([]byte, error) {
	if file == nil || file.UncompressedSize64 > uint64(limit) {
		return nil, fmt.Errorf("%w: required member missing or oversized", errArtifactShape)
	}

	reader, err := file.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errArtifactShape, err)
	}

	content, readErr := io.ReadAll(io.LimitReader(reader, limit+1))

	closeErr := reader.Close()
	if readErr != nil || closeErr != nil || int64(len(content)) > limit {
		return nil, fmt.Errorf("%w: invalid member content", errArtifactShape)
	}

	return content, nil
}
