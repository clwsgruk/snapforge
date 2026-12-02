package ledger

import (
	"archive/zip"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

type directEvidence struct {
	files []Record
	refs  []snapshot.PublicEvidence
}

func readDirectEvidence(event operation.Envelope, files map[string]*zip.File) (directEvidence, error) {
	var evidence directEvidence

	for _, ref := range event.PublicEvidence {
		member := ref.MemberPath()
		data, err := readDirectMember(files[member], operation.MaxPublicEvidenceLogBytes)
		if err != nil {
			return directEvidence{}, err
		}

		if ref.Size != len(data) || ref.Digest != operation.PayloadDigest(data) || !operation.PublicLogSafe(data) {
			return directEvidence{}, fmt.Errorf("%w: invalid public repair log", ErrArtifactBinding)
		}

		evidence.add(event, member, data, &ref)
		delete(files, member)
	}

	if event.Outcome == operation.OutcomeValidated {
		if err := evidence.readCandidate(event, files); err != nil {
			return directEvidence{}, err
		}
	}

	if len(files) != 0 {
		return directEvidence{}, fmt.Errorf("%w: unexpected repair result members", errArtifactShape)
	}

	return evidence, nil
}

func (e *directEvidence) readCandidate(event operation.Envelope, files map[string]*zip.File) error {
	data, err := readDirectMember(files["candidate.zip"], operation.MaxRepairCandidateZIPBytes)
	if err != nil {
		return err
	}

	bundle, err := operation.DecodeCandidateBundle(data, event)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrArtifactBinding, err)
	}

	e.add(event, "candidate.zip", data, nil)
	patch := bundle.Members[operation.RepairCandidatePatchPath]
	ref := operation.PublicEvidenceRef{
		Name: operation.RepairCandidatePatchPath, Kind: operation.PublicEvidencePatch, Iteration: event.RepairIteration,
		Size: len(patch), Digest: bundle.Manifest.PatchDigest,
	}
	e.add(event, operation.RepairCandidatePatchPath, patch, &ref)
	e.add(event, operation.RepairCandidateManifestPath, bundle.Members[operation.RepairCandidateManifestPath], nil)
	e.addCandidateLogs(event, bundle)
	delete(files, "candidate.zip")

	return nil
}

func (e *directEvidence) addCandidateLogs(event operation.Envelope, bundle operation.CandidateBundle) {
	for _, validator := range bundle.Manifest.Validators {
		for _, command := range validator.Commands {
			data := bundle.Members[command.LogPath]
			ref := operation.PublicEvidenceRef{
				Name: command.LogPath[len("evidence/"):], Kind: operation.PublicEvidenceLog,
				Iteration: event.RepairIteration, Size: len(data), Digest: command.LogDigest,
			}
			e.add(event, command.LogPath, data, &ref)
		}
	}
}

func (e *directEvidence) add(event operation.Envelope, member string, data []byte, ref *operation.PublicEvidenceRef) {
	path := operation.EvidencePath(event.OperationID, event.EventID, member)
	e.files = append(e.files, Record{Path: path, Content: data, Binary: member == "candidate.zip"})
	if ref != nil {
		e.refs = append(e.refs, snapshot.PublicEvidence{EventID: event.EventID, Member: member, Ref: *ref})
	}
}

func (r *reduction) storeDirectEvidence(event operation.Envelope, evidence directEvidence) error {
	if event.Kind != operation.KindRepair || event.Staging != nil {
		return nil
	}

	path := operation.EvidencePath(event.OperationID, event.EventID, "envelope.json")
	if err := putRecord(r.changes, path, event); err != nil {
		return err
	}

	record := r.state.Operations[event.OperationID]
	record.Operation.PublicEvidence = append(record.Operation.PublicEvidence, evidence.refs...)
	r.state.Operations[event.OperationID] = record
	r.storeOperationProjection(record.Operation)

	for _, file := range evidence.files {
		r.changes[file.Path] = file
	}

	return putRecord(r.changes, operationPath(event.OperationID), record)
}
