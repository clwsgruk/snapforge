package triage

import (
	"slices"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// PolicyRevision changes whenever classification semantics change. Maintenance
// includes it in durable finding workflow identity, independently of evidence format.
const PolicyRevision = operation.ClassificationPolicyRevision

// StrongConfidence is a policy weight, not a measured probability of correctness.
const StrongConfidence = operation.ClassificationStrongConfidence

// RecoveryPolicy identifies a recovery contract. Different contracts require
// review, even when both diagnoses are transient. The empty value is ordinary rerun.
type RecoveryPolicy string

const (
	// RecoveryOrdinary uses the ordinary retry budget and failed-run admission.
	RecoveryOrdinary = ""
	// RecoveryGitHubTimeout allows cancelled timeout runs and bypasses the retry budget.
	RecoveryGitHubTimeout = "github-timeout"
	// RecoverySnapcraftBadRequest bypasses the ordinary retry budget.
	RecoverySnapcraftBadRequest = "snapcraft-bad-request"
	// RecoveryPagesState requires deployment-state verification before recovery.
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

// Requires includes historical decisions that predate the Constraints field.
func (s Signal) Requires(policy RecoveryPolicy) bool {
	return s.Recovery == policy || slices.Contains(s.Constraints, policy)
}

// KnownRecovery rejects unknown stored recovery contracts without interpreting
// them as the ordinary default. Historical empty recovery remains supported.
func (s Signal) KnownRecovery() bool {
	if !s.Recovery.Valid() {
		return false
	}

	for _, policy := range s.Constraints {
		if !policy.Valid() {
			return false
		}
	}

	return true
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
