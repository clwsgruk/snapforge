package operation

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"strings"
)

const (
	// ControllerBranch is the source branch trusted to run operational workflows.
	ControllerBranch = "main"
	// ControllerRef is the fully qualified ref recorded on new claims.
	ControllerRef = "refs/heads/" + ControllerBranch
)

// RecordedControllerRef recognizes the refs found in signed controller history.
func RecordedControllerRef(ref string) bool {
	return ref == ControllerRef || ref == "refs/heads/gha"
}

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
	p.check(RecordedControllerRef(o.Ref), "unrecognized claim owner ref")

	return p.err()
}

// Owns reports whether a producer belongs to this claim's controller run.
func (o ClaimOwner) Owns(run Run) bool {
	return o.Run.Repository == run.Repository && o.Run.Workflow == run.Workflow && o.Run.ID == run.ID && run.Attempt >= o.Run.Attempt
}

// Authorizes reports whether the current controller can execute the reserved work.
func (o *ClaimOwner) Authorizes(run Run) bool {
	return o != nil && o.Ref == ControllerRef && o.Owns(run)
}

// PayloadDigest binds an artifact member to its exact bytes.
func PayloadDigest(data []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(data))
}

// ValidPayloadDigest reports whether value is a tagged lowercase SHA-256 digest.
func ValidPayloadDigest(value string) bool { return digest.MatchString(value) }

// RepairProducer reports whether a controller workflow can own repair jobs.
func RepairProducer(workflow string) bool {
	return workflow == MonitorWorkflow || workflow == "decision.yml"
}

const (
	// PublicEvidencePrompt identifies the rendered, public-safe agent messages.
	PublicEvidencePrompt = "prompt"
	// PublicEvidenceSession identifies the public record of one OpenCode session.
	PublicEvidenceSession = "session"
	// PublicEvidenceLog identifies a bounded redacted text log.
	PublicEvidenceLog = "log"
	// PublicEvidencePatch identifies an exact public patch from a repair round.
	PublicEvidencePatch = "patch"
	// MaxPublicEvidenceLogBytes bounds one redacted text member.
	MaxPublicEvidenceLogBytes = 4*MaxDiagnosticRunes + 1
	// MaxPublicEvidenceFiles bounds supplemental logs in one repair result.
	MaxPublicEvidenceFiles = 256
	// MaxSupplementalPatchBytes bounds a durable patch from one unvalidated round.
	MaxSupplementalPatchBytes = 2 << 20
)

var classificationEvidenceName = regexp.MustCompile(`^job-[1-9][0-9]{0,18}-(activity\.log|prompt\.txt|(?:retry-)?session\.json)$`)

var publicEvidenceName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,127}$`)

// PublicEvidenceRef binds a public classifier or repair file to its size and digest.
type PublicEvidenceRef struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Iteration int    `json:"iteration"`
	Size      int    `json:"size"`
	Digest    string `json:"digest"`
}

// MatchesPayload checks both the exact byte count and digest of a published file.
func (r PublicEvidenceRef) MatchesPayload(data []byte) bool {
	return len(data) == r.Size && PayloadDigest(data) == r.Digest
}

// MemberPath returns the upload path of this public evidence file.
func (r PublicEvidenceRef) MemberPath() string { return "public/" + r.Name }

// Validate verifies a projected public evidence file and its bounded metadata.
func (r PublicEvidenceRef) Validate() error {
	if !publicEvidenceName.MatchString(r.Name) || !IsDiagnostic(r.Name) || r.Iteration < 0 || r.Iteration > MaxRepairIterations ||
		r.Size < 0 || !ValidPayloadDigest(r.Digest) {
		return fmt.Errorf("%w: invalid public evidence reference", ErrInvalid)
	}

	if r.Iteration == 0 && !r.classificationMember() {
		return fmt.Errorf("%w: invalid classification evidence", ErrInvalid)
	}

	if r.Iteration > 0 && !r.validRoundName() {
		return fmt.Errorf("%w: agent evidence round mismatch", ErrInvalid)
	}

	switch r.Kind {
	case PublicEvidenceSession:
		if r.Size > 0 && r.Size <= MaxSessionBytes {
			return nil
		}
	case PublicEvidencePrompt:
		if r.Size > 0 && r.Size <= MaxPublicPromptBytes {
			return nil
		}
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

// SafeContent checks the bytes according to their declared kind.
func (r PublicEvidenceRef) SafeContent(data []byte) bool {
	switch r.Kind {
	case PublicEvidencePrompt:
		return PublicPromptSafe(data)
	case PublicEvidenceSession:
		if r.Iteration == 0 {
			return publicSessionSafe(data, "classify")
		}

		return publicSessionSafe(data, "remediate")
	case PublicEvidenceLog:
		return PublicLogSafe(data)
	case PublicEvidencePatch:
		return PublicPatchSafe(data)
	default:
		return false
	}
}

func (r PublicEvidenceRef) validRoundName() bool {
	prefix := fmt.Sprintf("round-%d-", r.Iteration)
	switch {
	case r.Kind == PublicEvidencePrompt || strings.HasSuffix(r.Name, "-prompt.txt"):
		return r.Kind == PublicEvidencePrompt && r.Name == prefix+"prompt.txt"
	case r.Kind == PublicEvidenceSession || strings.HasSuffix(r.Name, "-session.json"):
		return r.Kind == PublicEvidenceSession && (r.Name == prefix+"session.json" || r.Name == prefix+"retry-session.json")
	case strings.HasSuffix(r.Name, "-activity.log"):
		return r.Kind == PublicEvidenceLog && r.Name == prefix+"activity.log"
	default:
		return true
	}
}

func (r PublicEvidenceRef) classificationMember() bool {
	if !classificationEvidenceName.MatchString(r.Name) {
		return false
	}

	switch r.Kind {
	case PublicEvidencePrompt:
		return strings.HasSuffix(r.Name, "-prompt.txt")
	case PublicEvidenceLog:
		return strings.HasSuffix(r.Name, "-activity.log")
	case PublicEvidenceSession:
		return strings.HasSuffix(r.Name, "-session.json")
	default:
		return false
	}
}

// ForOperation binds unnumbered job evidence to classification and numbered rounds to repair.
func (r PublicEvidenceRef) ForOperation(kind Kind) bool {
	return (kind == KindRepair && r.Iteration > 0) || (kind == KindClassify && r.Iteration == 0 && r.classificationMember())
}

func (e Envelope) validatePublicEvidence(p *problems) {
	if len(e.PublicEvidence) == 0 {
		return
	}

	p.check((e.Kind == KindRepair || e.Kind == KindClassify) && e.Run != nil && RepairProducer(e.Run.Workflow) && e.Staging == nil &&
		e.Status.Terminal() && len(e.PublicEvidence) <= MaxPublicEvidenceFiles, "public evidence requires a terminal agent operation")
	seen := make(map[string]bool, len(e.PublicEvidence))
	patches := make(map[int]bool, MaxRepairIterations)

	for _, ref := range e.PublicEvidence {
		p.check(ref.Validate() == nil && ref.ForOperation(e.Kind) && ref.Iteration <= e.RepairIteration && !seen[ref.Name],
			"invalid or duplicate public evidence member")
		seen[ref.Name] = true

		if ref.Kind == PublicEvidencePatch {
			p.check(ref.Size <= MaxSupplementalPatchBytes && !patches[ref.Iteration] && ref.MatchesUnvalidatedRound(e.RepairAttempts), "supplemental patch must match an unvalidated round")
			patches[ref.Iteration] = true
		}
	}

	for _, ref := range e.PublicEvidence {
		if ref.Kind != PublicEvidenceSession {
			continue
		}

		scope := strings.TrimSuffix(ref.Name, "-session.json")
		scope, retry := strings.CutSuffix(scope, "-retry")
		p.check(seen[scope+"-prompt.txt"] && (!retry || seen[scope+"-session.json"]), "session has no matching prompt or initial invocation")
	}
}

// MatchesUnvalidatedRound binds supplemental patch bytes to a recorded attempt.
func (r PublicEvidenceRef) MatchesUnvalidatedRound(attempts []RepairAttemptSummary) bool {
	for _, round := range attempts {
		if round.Iteration != r.Iteration || round.PatchDigest != r.Digest {
			continue
		}

		switch round.Outcome {
		case RepairAttemptRejected, RepairAttemptOutcome(OutcomeValidatorUnavailable), RepairAttemptOutcome(OutcomeTimeBudgetExhausted):
			return true
		}
	}

	return false
}
