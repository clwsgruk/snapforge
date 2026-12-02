package operation

import (
	"crypto/sha256"
	"fmt"
	"regexp"
)

// ClaimOwner identifies the controller workflow that reserved an operation.
// Run.Attempt is the reserving attempt. A later attempt of the same run may
// publish if the trusted producer handoff identifies that attempt.
type ClaimOwner struct {
	Run Run    `json:"run"`
	Ref string `json:"ref"`
}

// Validate checks the owner coordinates stored on the public data branch.
func (o ClaimOwner) Validate() error {
	var p problems
	o.Run.validate(&p, "claim owner")
	p.check(o.Ref == "refs/heads/gha", "claim owner ref must be refs/heads/gha")

	return p.err()
}

// Owns reports whether a producer belongs to this claim's controller run.
func (o ClaimOwner) Owns(run Run) bool {
	return o.Run.Repository == run.Repository && o.Run.Workflow == run.Workflow && o.Run.ID == run.ID && run.Attempt >= o.Run.Attempt
}

// PayloadDigest binds an artifact member to its exact bytes.
func PayloadDigest(data []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(data))
}

// ValidPayloadDigest reports whether value is a tagged lowercase SHA-256 digest.
func ValidPayloadDigest(value string) bool { return digest.MatchString(value) }

func repairResultWorkflow(workflow string) bool {
	return workflow == "repair.yml" || workflow == "monitor.yaml" || workflow == "decision.yml"
}

const (
	// PublicEvidenceLog identifies a bounded redacted text log.
	PublicEvidenceLog = "log"
	// PublicEvidencePatch identifies the exact patch accepted by validation.
	PublicEvidencePatch = "patch"
	// MaxPublicEvidenceLogBytes bounds one redacted text member.
	MaxPublicEvidenceLogBytes = 4*MaxDiagnosticRunes + 1
	// MaxPublicEvidenceFiles bounds supplemental logs in one repair result.
	MaxPublicEvidenceFiles = 256
	// MaxSupplementalPatchBytes bounds a durable patch from one rejected round.
	MaxSupplementalPatchBytes = 2 << 20
)

var publicEvidenceName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,127}$`)

// PublicEvidenceRef binds an exact public repair evidence file.
type PublicEvidenceRef struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Iteration int    `json:"iteration"`
	Size      int    `json:"size"`
	Digest    string `json:"digest"`
}

// MemberPath returns the upload member path for a supplemental public log.
func (r PublicEvidenceRef) MemberPath() string { return "public/" + r.Name }

// EvidencePath locates immutable evidence in a verified data-branch revision.
// Callers supply validated operation and event IDs and a verified member path.
func EvidencePath(operationID, eventID, member string) string {
	return "evidence/" + operationID + "/" + eventID + "/" + member
}

// Validate verifies a projected public evidence file and its bounded metadata.
func (r PublicEvidenceRef) Validate() error {
	if !publicEvidenceName.MatchString(r.Name) || !IsDiagnostic(r.Name) || r.Iteration < 1 || r.Iteration > MaxRepairIterations ||
		r.Size < 0 || !ValidPayloadDigest(r.Digest) {
		return fmt.Errorf("%w: invalid public evidence reference", ErrInvalid)
	}

	switch r.Kind {
	case PublicEvidenceLog:
		if r.Size <= MaxPublicEvidenceLogBytes {
			return nil
		}
	case PublicEvidencePatch:
		if r.Size > 0 && r.Size <= MaxPublicPatchBytes {
			return nil
		}
	}

	return fmt.Errorf("%w: unsupported or oversized public evidence", ErrInvalid)
}

func (e Envelope) validatePublicEvidence(p *problems) {
	if len(e.PublicEvidence) == 0 {
		return
	}

	p.check(e.Kind == KindRepair && e.Run != nil && repairResultWorkflow(e.Run.Workflow) && e.Staging == nil &&
		e.Status.Terminal() && len(e.PublicEvidence) <= MaxPublicEvidenceFiles, "public evidence requires one terminal repair")
	seen := make(map[string]bool, len(e.PublicEvidence))
	patches := make(map[int]bool, MaxRepairIterations)

	for _, ref := range e.PublicEvidence {
		p.check(ref.Validate() == nil && ref.Iteration <= e.RepairIteration && !seen[ref.Name],
			"invalid or duplicate repair evidence member")
		seen[ref.Name] = true

		if ref.Kind == PublicEvidencePatch {
			p.check(ref.Size <= MaxSupplementalPatchBytes && !patches[ref.Iteration] && e.rejectedPatchBound(ref), "supplemental patch must match a rejected round")
			patches[ref.Iteration] = true
		}
	}
}

func (e Envelope) rejectedPatchBound(ref PublicEvidenceRef) bool {
	for _, round := range e.RepairAttempts {
		if round.Iteration == ref.Iteration && round.Outcome == RepairAttemptRejected && round.PatchDigest == ref.Digest {
			return true
		}
	}

	return false
}
