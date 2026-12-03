package operation

import (
	"testing"

	"hegel.dev/go/hegel"
)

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
