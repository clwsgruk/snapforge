package state

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func TestDecodeDocumentJSONPreservesDynamicNumbers(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		want  string
	}{
		{name: "large integer", input: `{"id":9007199254740993}`, want: `{"id":9007199254740993}`},
		{name: "int64 maximum", input: `{"id":9223372036854775807}`, want: `{"id":9223372036854775807}`},
		{name: "opaque overflow", input: `{"value":1e400}`, want: `{"value":1e400}`},
		{name: "decimal and exponent", input: `{"decimal":1.0,"exponent":1e3}`, want: `{"decimal":1.0,"exponent":1e3}`},
		{name: "nested arrays", input: `{"values":[9007199254740993,null,true]}`, want: `{"values":[9007199254740993,null,true]}`},
		{name: "null", input: `null`, want: `null`},
		{name: "duplicate key", input: `{"id":1,"id":2}`, want: `{"id":2}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var value map[string]any
			if err := decodeDocumentJSON([]byte(tc.input), &value); err != nil {
				t.Fatalf("decode: %v", err)
			}

			encoded, err := json.Marshal(value)
			if err != nil {
				t.Fatalf("encode projection: %v", err)
			}

			if string(encoded) != tc.want {
				t.Errorf("projection = %s, want %s", encoded, tc.want)
			}
		})
	}
}

func TestDecodeDocumentJSONPreservesTypedCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
	}{
		{name: "exact large integer", input: `{"id":9007199254740993}`},
		{name: "null", input: `null`},
		{name: "wrong field type", input: `{"id":"wrong"}`},
		{name: "decimal integer", input: `{"id":1.0}`},
		{name: "exponent integer", input: `{"id":1e3}`},
		{name: "integer overflow", input: `{"id":9223372036854775808}`},
		{name: "typed float overflow", input: `{"rate":1e400}`},
		{name: "empty input", input: ``},
		{name: "malformed input", input: `{"id":1,`},
		{name: "trailing value", input: `{"id":1} {}`},
		{name: "trailing garbage", input: `{"id":1} x`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type document struct {
				ID   int64   `json:"id"`
				Rate float64 `json:"rate"`
			}

			baseline := document{ID: 7, Rate: 0.5}
			projected := baseline
			baselineErr := json.Unmarshal([]byte(tc.input), &baseline)

			err := decodeDocumentJSON([]byte(tc.input), &projected)
			if reflect.TypeOf(err) != reflect.TypeOf(baselineErr) {
				t.Fatalf("error type = %T, want %T", err, baselineErr)
			}

			if err != nil && err.Error() != baselineErr.Error() {
				t.Errorf("error = %q, want %q", err, baselineErr)
			}

			if projected != baseline {
				t.Errorf("target = %+v, want unchanged compatibility %+v", projected, baseline)
			}
		})
	}
}

func TestDecodeDocumentJSONPreservesInvalidTargetErrors(t *testing.T) {
	var typedNil *int
	for _, tc := range []struct {
		name   string
		target any
	}{
		{name: "nil", target: nil},
		{name: "typed nil", target: typedNil},
		{name: "nonpointer", target: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			baselineErr := json.Unmarshal([]byte(`1`), tc.target)
			err := decodeDocumentJSON([]byte(`1`), tc.target)

			if _, ok := errors.AsType[*json.InvalidUnmarshalError](err); !ok {
				t.Fatalf("error = %T %v, want InvalidUnmarshalError", err, err)
			}

			if err.Error() != baselineErr.Error() {
				t.Errorf("error = %q, want %q", err, baselineErr)
			}
		})
	}
}

type documentJSONCapture string

func (d *documentJSONCapture) UnmarshalJSON(data []byte) error {
	*d = documentJSONCapture(data)

	return nil
}

func TestDecodeDocumentJSONPreservesRawAndCustomTargets(t *testing.T) {
	input := []byte(`{ "id":9007199254740993, "optional":null }`)

	var raw json.RawMessage
	if err := decodeDocumentJSON(input, &raw); err != nil {
		t.Fatalf("decode raw: %v", err)
	}

	if string(raw) != string(input) {
		t.Errorf("raw bytes = %s, want %s", raw, input)
	}

	var captured documentJSONCapture
	if err := decodeDocumentJSON(input, &captured); err != nil {
		t.Fatalf("decode custom: %v", err)
	}

	if string(captured) != string(input) {
		t.Errorf("custom bytes = %s, want %s", captured, input)
	}
}
