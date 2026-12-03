package databranch

import (
	"fmt"
)

// OperationPath locates the state and transitions of an operation by validated ID.
func OperationPath(id string) string { return "operations/" + id + "/state.json" }

// EventPath locates the publisher decision for a validated event ID.
func EventPath(id string) string { return "events/" + id + ".json" }

// MonitorPlanPath locates the admission decision shared by all attempts of a run.
func MonitorPlanPath(id int64) string { return fmt.Sprintf("runs/%d/plan.json", id) }

// RecoveryPath locates a maintenance attempt's accepted provisional outcomes.
func RecoveryPath(id int64, attempt int) string {
	return fmt.Sprintf("runs/%d/attempts/%d/recovery.json", id, attempt)
}

// MeasurementPath locates a maintenance attempt's branch measurement.
func MeasurementPath(id int64, attempt int) string {
	return fmt.Sprintf("runs/%d/attempts/%d/measurement.json", id, attempt)
}

// EvidencePath locates immutable evidence in a verified data-branch revision.
// Callers supply validated operation and event IDs and a verified member path.
func EvidencePath(operationID, eventID, member string) string {
	return "operations/" + operationID + "/evidence/" + eventID + "/" + member
}
