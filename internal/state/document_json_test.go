package state

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestDecodeDocumentJSONRejectsInvalidInputBeforeProjection(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
	}{
		{name: "malformed after valid field", input: `{"id":1,"unfinished":`},
		{name: "trailing value", input: `{"id":1} {}`},
		{name: "trailing garbage", input: `{"id":1} x`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := struct {
				ID int64 `json:"id"`
			}{ID: 7}

			err := decodeDocumentJSON([]byte(tc.input), &target)
			if _, ok := errors.AsType[*json.SyntaxError](err); !ok {
				t.Fatalf("decode error = %v, want syntax error", err)
			}

			if target.ID != 7 {
				t.Errorf("invalid input changed target ID to %d, want 7", target.ID)
			}
		})
	}
}
