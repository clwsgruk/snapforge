package remediation

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestWrapCommitBody(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{name: "boundary", body: strings.Repeat("a", 99), want: strings.Repeat("a", 99)},
		{name: "prose", body: strings.Repeat("word ", 20) + "end", want: strings.TrimSpace(strings.Repeat("word ", 20)) + "\nend"},
		{name: "paragraphs", body: strings.Repeat("a", 98) + " b\n\nNext paragraph.", want: strings.Repeat("a", 98) + "\nb\n\nNext paragraph."},
		{name: "indentation", body: "  " + strings.Repeat("a", 96) + " b", want: "  " + strings.Repeat("a", 96) + "\n  b"},
		{name: "unicode", body: strings.Repeat("é", 98) + " b", want: strings.Repeat("é", 98) + "\nb"},
		{name: "existing breaks", body: "Short line.\nAnother line.\n", want: "Short line.\nAnother line.\n"},
		{name: "tabs", body: "\tIndented text.", want: "        Indented text."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := wrapCommitBody(tc.body)
			if err != nil || got != tc.want {
				t.Fatalf("wrap body=%q want=%q error=%v", got, tc.want, err)
			}

			for _, line := range strings.Split(got, "\n") {
				if utf8.RuneCountInString(line) > 99 {
					t.Fatalf("wrapped line exceeds 99 columns: %q", line)
				}
			}
		})
	}
}

func TestWrapCommitBodyRejectsUnsplittableTokens(t *testing.T) {
	for _, body := range []string{strings.Repeat("a", 100), "https://example.com/" + strings.Repeat("a", 100), strings.Repeat(" ", 100)} {
		_, wrapCommitBodyErr := wrapCommitBody(body)
		if wrapCommitBodyErr == nil {
			t.Fatalf("accepted body exceeding 99 columns: %q", body)
		}
	}
}

func TestConventionalSubjectWidth(t *testing.T) {
	if !conventionalSubject("fix: " + strings.Repeat("é", 94)) {
		t.Fatal("rejected a 99-column subject")
	}

	if conventionalSubject("fix: " + strings.Repeat("é", 95)) {
		t.Fatal("accepted a 100-column subject")
	}
}
