package maintenance

import "testing"

func TestNotificationExecutionIDSeparatesObservationAndWrites(t *testing.T) {
	observe := notificationExecutionID("finding-1", false)
	writes := notificationExecutionID("finding-1", true)
	if observe == writes || observe != "notify:finding-1:observe" || writes != "notify:finding-1:writes" {
		t.Fatalf("notification IDs = %q and %q, want mode-specific IDs", observe, writes)
	}
}

func TestRemediationExecutionIDBindsClassification(t *testing.T) {
	first := remediationExecutionID("finding-1", "classification-a")
	second := remediationExecutionID("finding-1", "classification-b")
	if first == second || first != "remediate:finding-1:classification-a" {
		t.Fatalf("remediation IDs = %q and %q, want classification-specific IDs", first, second)
	}
}
