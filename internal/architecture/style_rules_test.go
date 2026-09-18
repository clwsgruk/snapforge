package architecture_test

import (
	"go/parser"
	"go/token"
	"slices"
	"testing"
)

func TestRepositoryGoDiagnostics(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		filename string
		source   string
		want     []string
	}{
		{name: "test context", filename: "sample_test.go", source: "package sample; func f() { context.Background() }", want: []string{"tests must derive base contexts from t.Context()"}},
		{name: "production context", filename: "sample.go", source: "package sample; func f() { context.Background() }"},
		{name: "derived context", filename: "sample_test.go", source: "package sample; func f() { t.Context() }"},
		{name: "untyped comparison", source: "package sample; func f() { reflect.DeepEqual(a,b) }", want: []string{"use a type-appropriate comparison instead of reflect.DeepEqual"}},
		{name: "bare failure", source: "package sample; func f() { t.Fatal(err) }", want: []string{"t.Fatal with a bare value must identify the failed operation"}},
		{name: "descriptive failure", source: `package sample; func f() { t.Fatal("read state:", err) }`},
		{name: "long receiver", source: "package sample; type S struct{}; func (service S) f() {}", want: []string{`receiver "service" must be a one- or two-letter type abbreviation`}},
		{name: "short receiver", source: "package sample; type S struct{}; func (s S) f() {}"},
		// These cases record the documented limitations of spelling-based checks.
		{name: "import alias is not resolved", filename: "sample_test.go", source: `package sample; import ctx "context"; func f() { ctx.Background() }`},
		{name: "shadowed selector is still checked", filename: "sample_test.go", source: "package sample; func f(context any) { context.Background() }", want: []string{"tests must derive base contexts from t.Context()"}},
		{name: "other test variable is not resolved", source: "package sample; func f() { tt.Fatal(err) }"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			parsed, err := parser.ParseFile(token.NewFileSet(), tc.filename, tc.source, 0)
			if err != nil {
				t.Fatalf("parse convention example: %v", err)
			}

			if got := repositoryGoDiagnostics(parsed, tc.filename); !slices.Equal(got, tc.want) {
				t.Errorf("convention diagnostics = %q, want %q", got, tc.want)
			}
		})
	}
}
