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
