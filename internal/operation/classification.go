package operation

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
)

const (
	// ClassificationWorkflow executes a scan's reserved agent assessment.
	ClassificationWorkflow = "classify.yml"
	// ClassificationPolicyRevision identifies the rules used before and after an agent.
	ClassificationPolicyRevision = "triage-v16"
	// ClassificationStrongConfidence is the authority threshold in that policy.
	ClassificationStrongConfidence = 0.80
	// ClassifierAgentID identifies results projected from trusted classifier runs.
	ClassifierAgentID = "agent:opencode"
)

var (
	classificationHead         = regexp.MustCompile(`^[0-9a-f]{40}$`)
	classificationWorkflowPath = regexp.MustCompile(`^\.github/workflows/[A-Za-z0-9_.-]+\.ya?ml$`)
)

// ClassificationSource binds a deterministic request for agent triage to its
// exact failed attempt and redacted evidence without publishing the evidence.
type ClassificationSource struct {
	FindingID      string    `json:"finding_id"`
	ObservationRef string    `json:"observation_ref"`
	ObservedAt     time.Time `json:"observed_at"`
	AssessmentID   string    `json:"assessment_id"`
	PolicyRevision string    `json:"policy_revision"`
	RunID          int64     `json:"run_id"`
	RunAttempt     int       `json:"run_attempt"`
	HeadSHA        string    `json:"head_sha"`
	WorkflowPath   string    `json:"workflow_path"`
	EvidenceDigest string    `json:"evidence_digest"`
}

// Validate checks the complete stored shape. Current policy eligibility is
// checked independently so prior revisions remain readable after upgrades.
func (s ClassificationSource) Validate() error {
	if !identifier.MatchString(s.FindingID) || !strings.HasPrefix(s.FindingID, "finding-") ||
		s.ObservationRef == "" || !IsDiagnostic(s.ObservationRef) ||
		s.ObservedAt.IsZero() || s.ObservedAt.Location() != time.UTC || s.ObservedAt.Nanosecond() != 0 ||
		!identifier.MatchString(s.AssessmentID) || !strings.HasPrefix(s.AssessmentID, "classification-") ||
		!identifier.MatchString(s.PolicyRevision) || s.RunID < 1 || s.RunAttempt < 1 ||
		!classificationHead.MatchString(s.HeadSHA) || !classificationWorkflowPath.MatchString(s.WorkflowPath) ||
		!digest.MatchString(s.EvidenceDigest) {
		return fmt.Errorf("%w: invalid classification source", ErrInvalid)
	}

	return nil
}

// ClassificationID returns the operation identity for this subject and exact
// observation. All coordinates are encoded canonically before hashing.
func (s ClassificationSource) ClassificationID(repo string) string {
	data, _ := json.Marshal(s)
	sum := sha256.Sum256(append(append([]byte(repo), 0), data...))

	return "op-classify-" + hex.EncodeToString(sum[:16])
}

// AssessmentID returns a deterministic triage record identity.
func AssessmentID(findingID, observationRef, policy, classifierID string) string {
	sum := sha256.Sum256([]byte(findingID + "\x00" + observationRef + "\x00" + policy + "\x00" + classifierID))

	return "classification-" + hex.EncodeToString(sum[:16])
}

// MatchesFinding verifies the source against the exact projected finding.
func (s ClassificationSource) MatchesFinding(f observation.Finding) bool {
	return f.Kind == "failed-run" && f.Status == observation.FindingOpen && f.ID == s.FindingID &&
		f.ObservationRef == s.ObservationRef && f.LastSeenAt.Equal(s.ObservedAt) &&
		f.SourceURL == fmt.Sprintf("https://github.com/%s/actions/runs/%d/attempts/%d", f.Repository, s.RunID, s.RunAttempt)
}

// MatchesRun verifies all observed failed-run coordinates.
func (s ClassificationSource) MatchesRun(repo string, run observation.WorkflowRun) bool {
	return run.Repository == repo && run.ID == s.RunID && run.Attempt == s.RunAttempt &&
		run.HeadSHA == s.HeadSHA && run.Path == s.WorkflowPath
}

// MatchesAssessment requires the exact inconclusive deterministic assessment.
// The initial assessment cannot be authoritative, blocked or mixed-review.
func (s ClassificationSource) MatchesAssessment(repo string, c observation.Classification) bool {
	return c.ID == s.AssessmentID && c.FindingID == s.FindingID && c.Repository == repo &&
		c.CreatedAt.Equal(s.ObservedAt) && !c.Authoritative && c.Disposition == observation.Unknown &&
		(c.ClassifierID == "unclassified" || c.ClassifierID == "unclassified-job" || c.ClassifierID == "unclassified-jobs") &&
		c.ID == AssessmentID(s.FindingID, s.ObservationRef, s.PolicyRevision, c.ClassifierID)
}

// SameEvidence reports whether two observations evaluated the same repository
// finding, exact run and evidence under one deterministic classification policy.
func (s ClassificationSource) SameEvidence(other ClassificationSource) bool {
	return s.FindingID == other.FindingID && s.PolicyRevision == other.PolicyRevision && s.RunID == other.RunID &&
		s.RunAttempt == other.RunAttempt && s.HeadSHA == other.HeadSHA && s.WorkflowPath == other.WorkflowPath &&
		s.EvidenceDigest == other.EvidenceDigest
}

// ClassificationReason returns fixed public diagnostics for classifier outcomes.
func ClassificationReason(outcome Outcome) string {
	switch outcome {
	case OutcomeCompleted:
		return "Sandboxed triage assessed the reserved failed attempt."
	case OutcomeAgentImagePullFailed:
		return "The pinned triage image could not be pulled."
	case OutcomeProviderKeyMissing:
		return "The repair-agent environment did not supply an OpenRouter key."
	case OutcomeProviderUnavailable:
		return "The triage model provider was unavailable."
	case OutcomeProviderRefusal:
		return "The triage model provider declined to classify the evidence."
	case OutcomeStaleBinding:
		return "The classification reservation no longer matches the current failed attempt and policy."
	case OutcomeCancelled:
		return "The classification job was cancelled."
	default:
		return "The classification worker did not produce a usable verdict."
	}
}

// ClassificationResult is the only publishable agent verdict. Summaries,
// explanations, logs and provider output never appear in this contract.
type ClassificationResult struct {
	Source      ClassificationSource    `json:"source"`
	Disposition observation.Disposition `json:"disposition"`
	Confidence  float64                 `json:"confidence"`
}

// Validate checks a verdict and its independent source binding.
func (r ClassificationResult) Validate() error {
	if err := r.Source.Validate(); err != nil {
		return err
	}

	switch r.Disposition {
	case observation.Transient, observation.NonTransient, observation.Blocked, observation.Unknown:
	default:
		return fmt.Errorf("%w: unknown classification disposition", ErrInvalid)
	}

	if math.IsNaN(r.Confidence) || math.IsInf(r.Confidence, 0) || r.Confidence < 0 || r.Confidence > 1 ||
		(r.Disposition != observation.Unknown && r.Confidence < ClassificationStrongConfidence) {
		return fmt.Errorf("%w: invalid classification confidence", ErrInvalid)
	}

	return nil
}

func validateClassification(event Envelope, p *problems) {
	p.check((event.Classification != nil) == (event.Kind == KindClassify && event.Outcome == OutcomeCompleted),
		"classification result is required only for a completed classification operation")

	if event.Kind != KindClassify {
		return
	}

	p.check(strings.HasPrefix(event.OperationID, "op-classify-") && event.Subject.Repository != "" &&
		strings.HasPrefix(event.Subject.FindingID, "finding-") && event.Subject.ActionID == "" && event.Subject.ProposalID == "" &&
		event.RequestID == "" && event.Intent == nil && event.Lineage == (Lineage{}) && !event.OperatorRetryAllowed &&
		len(event.Evidence) == 0 && event.Run != nil && (event.Run.Workflow == ClassificationWorkflow || event.Run.Workflow == "monitor.yaml"),
		"classification must run with an exact finding subject and no evidence artifacts or effect bindings")

	if !event.IsRecovered() {
		p.check(event.Reason == ClassificationReason(event.Outcome), "classification requires fixed public diagnostics")
		p.check(event.Outcome == OutcomeCompleted || event.Outcome == OutcomeStaleBinding || event.Outcome == OutcomeProviderRefusal ||
			event.Outcome == OutcomeProviderUnavailable || event.Outcome == OutcomeAgentImagePullFailed ||
			event.Outcome == OutcomeProviderKeyMissing || event.Outcome == OutcomeWorkerError || event.Outcome == OutcomeCancelled,
			"classification has an unsupported outcome")
	}

	if result := event.Classification; result != nil {
		p.check(result.Validate() == nil && result.Source.FindingID == event.Subject.FindingID &&
			result.Source.ClassificationID(event.Subject.Repository) == event.OperationID,
			"classification result does not match the operation")
	}
}

func validateClassificationSources(p *problems, field string, r RepositoryScan) {
	p.check(len(r.ClassificationSources) <= len(r.Findings), "%s has too many classification sources", field)

	seen := make(map[string]bool)

	for _, source := range r.ClassificationSources {
		var findingOK, runOK, assessmentOK bool

		for _, finding := range r.Findings {
			findingOK = findingOK || source.MatchesFinding(finding)
		}

		if r.Observation != nil {
			for _, run := range r.Observation.FailedRuns {
				runOK = runOK || source.MatchesRun(r.Repository, run)
			}
		}

		for _, assessment := range r.Classifications {
			assessmentOK = assessmentOK || source.MatchesAssessment(r.Repository, assessment)
		}

		p.check(r.Complete && source.Validate() == nil && !seen[source.FindingID] && findingOK && runOK && assessmentOK,
			"%s has an invalid or misbound classification source", field)
		seen[source.FindingID] = true
	}
}
