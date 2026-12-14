package ledger

import (
	"archive/zip"
	"context"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

type directEvidence struct {
	files []Record
	refs  []databranch.PublicEvidence
}

func readDirectEvidence(event operation.Envelope, files map[string]*zip.File) (directEvidence, error) {
	var evidence directEvidence

	if event.Outcome == operation.OutcomeValidated {
		if len(event.Evidence) != 1 || event.Evidence[0].Kind != "repair-candidate" {
			return directEvidence{}, fmt.Errorf("%w: validation must identify one candidate", ErrArtifactBinding)
		}
	} else if len(event.Evidence) != 0 {
		return directEvidence{}, fmt.Errorf("%w: only a validated repair may identify a candidate", ErrArtifactBinding)
	}

	for _, ref := range event.PublicEvidence {
		member := ref.MemberPath()

		data, err := readSupplementalEvidence(files[member], ref)
		if err != nil {
			return directEvidence{}, err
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
		return directEvidence{}, fmt.Errorf("%w: unexpected agent result members", errArtifactShape)
	}

	return evidence, nil
}

func readSupplementalEvidence(file *zip.File, ref operation.PublicEvidenceRef) ([]byte, error) {
	data, err := readDirectMember(file, int64(ref.Size))
	if err != nil {
		return nil, err
	}

	if len(data) != ref.Size || operation.PayloadDigest(data) != ref.Digest {
		return nil, fmt.Errorf("%w: public evidence bytes differ from the manifest", ErrArtifactBinding)
	}

	if ref.SafeContent(data) {
		return data, nil
	}

	return nil, fmt.Errorf("%w: invalid public evidence", ErrArtifactBinding)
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
	path := databranch.EvidencePath(event.OperationID, event.EventID, member)

	e.files = append(e.files, Record{Path: path, Content: data, Binary: member == "candidate.zip"})
	if ref != nil {
		e.refs = append(e.refs, databranch.PublicEvidence{EventID: event.EventID, Member: member, Ref: *ref})
	}
}

func (r *reduction) storeDirectEvidence(event operation.Envelope, evidence directEvidence) error {
	if event.Staging != nil || (event.Kind != operation.KindRepair && len(evidence.refs) == 0) {
		return nil
	}

	path := databranch.EvidencePath(event.OperationID, event.EventID, "envelope.json")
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

	return putRecord(r.changes, databranch.OperationPath(event.OperationID), record)
}

func (a *GitAPI) verifiedStagedCandidate(ctx context.Context, head Head, event operation.Envelope) (*operation.RepairCandidate, error) {
	stage := event.Staging
	path := databranch.EvidencePath(event.OperationID, stage.ValidationEventID, operation.RepairCandidateManifestPath)

	data, err := a.fileAtPath(ctx, path, head.CommitSHA)
	if err != nil {
		return nil, fmt.Errorf("read durable validated candidate: %w", err)
	}

	candidate, err := operation.DecodeRepairCandidate(data)
	if err != nil {
		return nil, fmt.Errorf("decode durable validated candidate: %w", err)
	}

	proposal := stage.Proposal
	if candidate.OperationID != event.OperationID || candidate.Repository != event.Subject.Repository ||
		candidate.FindingID != event.Subject.FindingID || candidate.BaseSHA != proposal.BaseSHA ||
		candidate.TreeSHA != proposal.TreeSHA || candidate.PatchDigest != proposal.PatchDigest || candidate.PRTitle != proposal.PRTitle {
		return nil, fmt.Errorf("%w: staged proposal differs from the validated candidate", ErrBindingConflict)
	}

	return &candidate, nil
}
