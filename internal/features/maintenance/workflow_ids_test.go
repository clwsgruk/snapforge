package maintenance

import (
	"testing"
	"time"
)

func TestNotificationExecutionIDSeparatesObservationAndWrites(t *testing.T) {
	observedAt := time.Date(2026, time.September, 4, 14, 0, 0, 0, time.UTC)
	observe := notificationExecutionID("finding-1", false, observedAt)

	writes := notificationExecutionID("finding-1", true, observedAt)
	if observe == writes || observe != "notify:finding-1:observe:20260904T140000.000000000Z" || writes != "notify:finding-1:writes:20260904T140000.000000000Z" {
		t.Fatalf("notification IDs = %q and %q, want mode-specific IDs", observe, writes)
	}
}

func TestNotificationExecutionIDSeparatesObservations(t *testing.T) {
	firstObservation := time.Date(2026, time.September, 4, 13, 0, 0, 0, time.UTC)
	secondObservation := firstObservation.Add(time.Hour)
	first := notificationExecutionID("finding-1", true, firstObservation)

	second := notificationExecutionID("finding-1", true, secondObservation)
	if first == second {
		t.Fatalf("notification IDs = %q and %q, want observation-specific IDs", first, second)
	}

	firstFinding := notificationFindingExecutionID("finding-1", true, firstObservation)

	secondFinding := notificationFindingExecutionID("finding-1", true, secondObservation)
	if firstFinding == secondFinding {
		t.Fatalf("finding IDs = %q and %q, want observation-specific IDs", firstFinding, secondFinding)
	}
}

func TestRemediationExecutionIDBindsClassification(t *testing.T) {
	first := remediationExecutionID("finding-1", "classification-a")

	second := remediationExecutionID("finding-1", "classification-b")
	if first == second || first != "remediate:finding-1:classification-a" {
		t.Fatalf("remediation IDs = %q and %q, want classification-specific IDs", first, second)
	}
}

func TestRerunExecutionIDBindsClassification(t *testing.T) {
	first := rerunExecutionID("finding-1", "classification-a")

	second := rerunExecutionID("finding-1", "classification-b")
	if first == second || first != "rerun:finding-1:classification-a" {
		t.Fatalf("rerun IDs = %q and %q, want classification-specific IDs", first, second)
	}
}

func TestRemediationChildExecutionIDsBindParent(t *testing.T) {
	t.Parallel()

	firstAgent := agentExecutionID("remediate:finding-1:classification-a", 1)

	secondAgent := agentExecutionID("retry-2", 1)
	if firstAgent == secondAgent || firstAgent != "agent:remediate-finding-1-classification-a:1" {
		t.Fatalf("agent IDs = %q and %q, want parent-specific IDs", firstAgent, secondAgent)
	}

	firstValidation := validationExecutionID("remediate:finding-1:classification-a", 1)

	secondValidation := validationExecutionID("retry-2", 1)
	if firstValidation == secondValidation || firstValidation != "validate:remediate-finding-1-classification-a:1" {
		t.Fatalf("validation IDs = %q and %q, want parent-specific IDs", firstValidation, secondValidation)
	}
}
