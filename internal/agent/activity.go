package agent

import (
	"errors"
	"path/filepath"
	"slices"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

// EvidenceRecorder writes public files outside both mounts. Each worker invokes
// its agent sequentially. Classification includes the accumulated refs in its envelope.
type EvidenceRecorder struct {
	Directory string
	Files     []operation.PublicEvidenceRef
}

var errInvalidAgentEvidence = errors.New("agent evidence failed public content checks")

func (r *EvidenceRecorder) prompt(input RunInput, messages agentMessages) error {
	slots := 2 // prompt and session
	if input.Task.Purpose == Classify {
		slots++ // a format retry starts a second session
	}

	if len(r.Files)+slots > operation.MaxPublicEvidenceFiles {
		return &stageFailure{stage: "agent-evidence-limit", cause: operation.ErrInvalid}
	}

	if slices.ContainsFunc(r.Files, func(ref operation.PublicEvidenceRef) bool { return ref.Name == input.EvidenceName+"-prompt.txt" }) {
		return &stageFailure{stage: "agent-duplicate-attempt", cause: operation.ErrInvalid}
	}

	key, err := providerCredential(input.Profile.credentialPath)
	if err != nil {
		return err
	}

	data, err := messages.publicPrompt(input.Task, key)
	if err != nil {
		return err
	}

	return r.write(input.EvidenceName+"-prompt.txt", operation.PublicEvidencePrompt, input.Iteration, data)
}

func (r *EvidenceRecorder) write(name, kind string, round int, data []byte) error {
	ref := operation.PublicEvidenceRef{Name: name, Kind: kind, Iteration: round, Size: len(data), Digest: operation.PayloadDigest(data)}
	if err := ref.Validate(); err != nil {
		return err
	}

	if !ref.SafeContent(data) {
		return errInvalidAgentEvidence
	}

	if err := workerprocess.WriteFile(filepath.Join(r.Directory, name), data); err != nil {
		return err
	}

	r.Files = append(r.Files, ref)

	return nil
}
