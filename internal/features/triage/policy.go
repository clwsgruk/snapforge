package triage

// PolicyRevision changes whenever classification semantics change. Maintenance
// includes it in durable finding workflow identity, independently of evidence format.
const PolicyRevision = "triage-v14"

// StrongConfidence is a policy weight, not a measured probability of correctness.
const StrongConfidence = 0.80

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
