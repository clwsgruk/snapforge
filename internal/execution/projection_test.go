package execution

import (
	"encoding/json"
	"errors"
	"maps"
	"testing"
)

func TestStructuredOutputRepresentations(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input any
		want  string
	}{
		{name: "nil"},
		{name: "plain text", input: "plain text"},
		{name: "JSON string scalar", input: `"plain text"`},
		{name: "boolean scalar", input: true},
		{name: "number scalar", input: 42},
		{name: "null scalar", input: "null"},
		{name: "empty bytes", input: []byte{}},
		{name: "invalid object", input: `{"status":`},
		{name: "trailing value", input: `{} []`},
		{name: "unsupported marshal input", input: make(chan bool)},
		{name: "map", input: map[string]string{"status": "passed"}, want: `{"status":"passed"}`},
		{name: "typed slice", input: []int{1, 2}, want: `[1,2]`},
		{name: "trimmed JSON text", input: "  {\"status\":\"passed\"}\n", want: `{"status":"passed"}`},
		{name: "JSON bytes", input: []byte(`{"status":"passed"}`), want: `{"status":"passed"}`},
		{name: "raw JSON array", input: json.RawMessage(`[1,2]`), want: `[1,2]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			output := structuredOutput(tc.input)
			if string(output) != tc.want {
				t.Errorf("structuredOutput() = %s, want %s", output, tc.want)
			}

			if tc.want == "" && output != nil {
				t.Errorf("scalar/invalid output = %v, want nil", output)
			}
		})
	}
}

func TestStructuredOutputOwnsItsBytes(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  bool
	}{
		{name: "byte slice"},
		{name: "raw message", raw: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := []byte(`{"value":"saved"}`)

			var input any = source
			if tc.raw {
				input = json.RawMessage(source)
			}

			output := structuredOutput(input)
			if string(output) != `{"value":"saved"}` {
				t.Fatalf("initial output = %s", output)
			}

			source[10] = 'X'

			if string(output) != `{"value":"saved"}` {
				t.Errorf("source mutation changed projected bytes: %s", output)
			}

			output[10] = 'Y'

			if source[10] != 'X' {
				t.Errorf("projected mutation changed source byte to %q", source[10])
			}
		})
	}
}

func TestAttributesRequireRepositoryAndKind(t *testing.T) {
	for _, tc := range []struct {
		name       string
		repository string
		kind       string
		finding    string
		want       map[string]any
		wantError  error
	}{
		{name: "missing repository", kind: "repository-scan", wantError: errInvalidWorkflowAttributes},
		{name: "whitespace repository", repository: " \t", kind: "repository-scan", wantError: errInvalidWorkflowAttributes},
		{name: "missing kind", repository: "example/repo", wantError: errInvalidWorkflowAttributes},
		{name: "whitespace kind", repository: "example/repo", kind: " \n", wantError: errInvalidWorkflowAttributes},
		{name: "repository without finding", repository: "example/repo", kind: "repository-scan", want: map[string]any{RepositoryAttribute: "example/repo", KindAttribute: "repository-scan"}},
		{name: "finding metadata", repository: "example/repo", kind: "repair", finding: "finding", want: map[string]any{RepositoryAttribute: "example/repo", KindAttribute: "repair", FindingAttribute: "finding"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Attributes(tc.repository, tc.kind, tc.finding)
			if !errors.Is(err, tc.wantError) {
				t.Errorf("Attributes() error = %v, want %v", err, tc.wantError)
			}

			if !maps.Equal(got, tc.want) {
				t.Errorf("attributes = %v, want %v", got, tc.want)
			}
		})
	}
}
