package ledger

import (
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"

	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestArtifactQuarantineDoesNotClobberValidReceipt(t *testing.T) {
	t.Parallel()

	_, valid := testScanEvents(42, "snapcrafters/repository", time.Unix(1_700_000_000, 0).UTC(), nil)

	change, err := Apply(testBase(), []operation.Envelope{valid}, testOptions())
	if err != nil {
		t.Fatalf("Apply(): %v", err)
	}

	change, err = ApplyQuarantine(change, []QuarantineInput{{ArtifactID: 99, EventID: valid.EventID, Reason: "forged artifact"}}, testOptions())
	if err != nil {
		t.Fatalf("ApplyQuarantine(): %v", err)
	}

	for _, record := range change.Records {
		switch record.Path {
		case auditIndexPath(valid.EventID):
			receipt, err := databranch.DecodeAuditRecord(record.Content)
			if err != nil || !receipt.Accepted {
				t.Fatalf("valid receipt was overwritten: %+v, %v", receipt, err)
			}
		case "publication/quarantine/artifact-99.json":
			receipt, err := databranch.DecodeAuditRecord(record.Content)
			if err != nil || receipt.Accepted || receipt.Entry.EventID != "artifact-99" {
				t.Fatalf("artifact quarantine is not a separate rejected receipt: %+v, %v", receipt, err)
			}
		}
	}

	for _, entry := range change.Dashboard.Quarantined {
		if entry.ArtifactID == 99 && (entry.EventID != "artifact-99" || entry.ClaimedEventID != valid.EventID) {
			t.Fatalf("claimed event ID was not isolated as unverified: %+v", entry)
		}
	}
}
