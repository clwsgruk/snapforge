package classifierstats

import (
	"encoding/json"
	"errors"
	"io"
	"testing"
)

func TestRedactJSONPreservesNumbersAndStructure(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		want        string
		wantChanged bool
	}{
		{
			name:  "large positive integer",
			input: `{"revision":9007199254740993}`,
			want:  `{"revision":9007199254740993}`,
		},
		{
			name:  "large negative integer",
			input: `-9007199254740993`,
			want:  `-9007199254740993`,
		},
		{
			name:        "nested numbers alongside redaction",
			input:       `{"evidence":[{"id":18446744073709551615,"line":9007199254740993,"text":"token=secret"},null,true],"rate":1.234567890123456789,"scale":1e400}`,
			want:        `{"evidence":[{"id":18446744073709551615,"line":9007199254740993,"text":"token=[redacted]"},null,true],"rate":1.234567890123456789,"scale":1e400}`,
			wantChanged: true,
		},
		{
			name:  "numeric spelling retained",
			input: `[-0,1.00,1E+30]`,
			want:  `[-0,1.00,1E+30]`,
		},
		{
			name:  "formatting alone is not redaction",
			input: " { \"count\" : 42 } \n",
			want:  `{"count":42}`,
		},
		{
			name:        "authorization object is replaced",
			input:       `{"Authorization":{"count":9007199254740993},"index":9007199254740993}`,
			want:        `{"Authorization":"[redacted]","index":9007199254740993}`,
			wantChanged: true,
		},
		{
			name:        "authorization null is replaced",
			input:       `{"authorization":null}`,
			want:        `{"authorization":"[redacted]"}`,
			wantChanged: true,
		},
		{
			name:        "already redacted authorization records replacement",
			input:       `{"authorization":"[redacted]"}`,
			want:        `{"authorization":"[redacted]"}`,
			wantChanged: true,
		},
		{
			name: "empty input becomes null",
			want: `null`,
		},
		{
			name:  "null stays null",
			input: `null`,
			want:  `null`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, changed, err := RedactJSON(json.RawMessage(tc.input))
			if err != nil {
				t.Fatalf("RedactJSON() failed: %v", err)
			}

			if string(got) != tc.want {
				t.Errorf("RedactJSON() = %s, want %s", got, tc.want)
			}

			if changed != tc.wantChanged {
				t.Errorf("changed = %v, want %v", changed, tc.wantChanged)
			}
		})
	}
}

func TestRedactJSONRejectsInvalidOrTrailingInput(t *testing.T) {
	tests := []struct {
		name            string
		input           string
		wantError       error
		wantSyntaxError bool
	}{
		{name: "two objects", input: `{} {}`, wantError: errTrailingJSON},
		{name: "two scalar values", input: `1 true`, wantError: errTrailingJSON},
		{name: "trailing malformed text", input: `{"count":42} invalid`, wantSyntaxError: true},
		{name: "malformed first value", input: `{"count":`, wantError: io.ErrUnexpectedEOF},
		{name: "whitespace alone", input: " \n\t", wantError: io.EOF},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, changed, err := RedactJSON(json.RawMessage(tc.input))
			if tc.wantSyntaxError {
				if _, ok := errors.AsType[*json.SyntaxError](err); !ok {
					t.Errorf("RedactJSON() error = %v, want json.SyntaxError", err)
				}
			} else if !errors.Is(err, tc.wantError) {
				t.Errorf("RedactJSON() error = %v, want %v", err, tc.wantError)
			}

			if got != nil {
				t.Errorf("RedactJSON() = %s, want nil", got)
			}

			if changed {
				t.Error("changed = true, want false on rejected input")
			}
		})
	}
}
