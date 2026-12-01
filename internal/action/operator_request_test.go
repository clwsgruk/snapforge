package action

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func actionRequestFixture(kind operation.Kind) OperatorRequest {
	return OperatorRequest{
		SchemaVersion:   operatorRequestSchema,
		OperationID:     "op-" + string(kind) + "-req-action",
		RequestID:       "req-action",
		Action:          operation.ActionRerun,
		SubjectID:       "action-one",
		ExpectedBinding: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Actor:           operation.OperatorActor,
		Subject:         operation.Subject{Repository: "snapcrafters/example", FindingID: "finding-one", ActionID: "action-one"},
		Lineage:         operation.Lineage{ParentOperationID: "op-repair-one"},
	}
}

func TestActionRequestRejectsUnknownFields(t *testing.T) {
	data, err := json.Marshal(actionRequestFixture(operation.KindDecision))
	if err != nil {
		t.Fatalf("marshal request fixture: %v", err)
	}

	hegel.Test(t, func(ht *hegel.T) {
		suffix := hegel.Draw(ht, hegel.Text().MaxSize(64))

		key, err := json.Marshal("unknown:" + suffix)
		if err != nil {
			ht.Fatalf("marshal field name: %v", err)
		}

		bad := append([]byte{}, data[:len(data)-1]...)
		bad = append(bad, ',')
		bad = append(bad, key...)
		bad = append(bad, ":null}"...)

		if _, err := decodeOperatorRequest(bad, operation.KindDecision); !errors.Is(err, ErrOperatorRequest) {
			ht.Fatalf("decode request with an unexpected field: %v", err)
		}
	})
}
