package triage

import (
	"slices"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// PolicyRevision binds assessments and agent reservations to classification
// semantics independently of the evidence format.
const PolicyRevision = operation.ClassificationPolicyRevision

// StrongConfidence is a policy weight, not a measured probability of correctness.
const StrongConfidence = operation.ClassificationStrongConfidence

// RecoveryPolicy identifies a recovery contract. Different contracts require
// review, even when both diagnoses are transient. The empty value is ordinary rerun.
type RecoveryPolicy string

const (
	// RecoveryOrdinary identifies the default failed-job rerun policy.
	RecoveryOrdinary = ""
	// RecoveryGitHubTimeout also permits reruns of cancelled or timed-out attempts with a trusted timeout diagnosis.
	RecoveryGitHubTimeout = "github-timeout"
	// RecoverySnapcraftBadRequest distinguishes remote BadRequest failures during job consensus.
	RecoverySnapcraftBadRequest = "snapcraft-bad-request"
	// RecoveryPagesState flags a Pages deployment for a live state check before recovery.
	RecoveryPagesState = "pages-state"
)

// Valid reports whether the policy has a known action contract. Unknown stored
// policies must never fall through to an ordinary rerun.
func (p RecoveryPolicy) Valid() bool {
	switch p {
	case RecoveryOrdinary, RecoveryGitHubTimeout, RecoverySnapcraftBadRequest, RecoveryPagesState:
		return true
	default:
		return false
	}
}

// Requires reports whether the decision or its constraints require the policy.
func (s Signal) Requires(policy RecoveryPolicy) bool {
	return s.Recovery == policy || slices.Contains(s.Constraints, policy)
}

func appendPolicies(values []RecoveryPolicy, additions ...RecoveryPolicy) []RecoveryPolicy {
	for _, addition := range additions {
		if !slices.Contains(values, addition) {
			values = append(values, addition)
		}
	}

	slices.Sort(values)

	return values
}
