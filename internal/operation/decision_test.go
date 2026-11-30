package operation

import (
	"strings"
	"testing"

	"hegel.dev/go/hegel"
)

func TestDecisionRunNameRejectsNonCanonicalInputs(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		requestID := hegel.Draw(ht, identifiers)
		subject := Subject{
			Repository: hegel.Draw(ht, repositories), FindingID: drawOptional(ht, identifiers),
			ProposalID: drawOptional(ht, identifiers), ActionID: drawOptional(ht, identifiers),
		}
		lineage := Lineage{ParentOperationID: drawOptional(ht, identifiers), RetryOf: drawOptional(ht, identifiers)}

		intent := NewIntent(ActionRerun, "action-one", "binding-one", "").Digest()

		runName, err := DecisionRunName(KindDecision, subject, lineage, requestID, OperatorActor, intent)
		if err != nil {
			ht.Fatalf("DecisionRunName(): %v", err)
		}

		if !strings.HasPrefix(runName, "snapforge:decision:op=op-decision-"+requestID+";repo="+subject.Repository+";") ||
			!strings.HasSuffix(runName, ";actor="+OperatorActor+";intent="+intent) {
			ht.Fatalf("run name %q does not preserve its binding", runName)
		}

		mutations := []struct{ field, value string }{
			{field: "request", value: requestID + ";actor=github-actions[bot]"},
			{field: "actor", value: "github-actions[bot]"},
			{field: "repo", value: subject.Repository + ";request=forged"},
			{field: "finding", value: subject.FindingID + ";proposal=forged"},
		}
		mutation := mutations[hegel.Draw(ht, hegel.Integers(0, len(mutations)-1))]

		switch mutation.field {
		case "request":
			requestID = mutation.value
		case "repo":
			subject.Repository = mutation.value
		case "finding":
			subject.FindingID = mutation.value
		}

		actor := OperatorActor
		if mutation.field == "actor" {
			actor = mutation.value
		}

		if _, err := DecisionRunName(KindDecision, subject, lineage, requestID, actor, intent); err == nil {
			ht.Fatalf("mutation %s=%q was accepted", mutation.field, mutation.value)
		}
	})
}

func TestIDForRequestIsDeterministic(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		requestID := hegel.Draw(ht, identifiers)

		decision, err := IDForRequest(KindDecision, requestID)
		if err != nil {
			ht.Fatalf("IDForRequest(): %v", err)
		}

		apply, err := IDForRequest(KindApply, requestID)
		if err != nil {
			ht.Fatalf("IDForRequest(): %v", err)
		}

		if decision != "op-decision-"+requestID || apply != "op-apply-"+requestID {
			ht.Fatalf("operation IDs = %q and %q", decision, apply)
		}
	})
}
