package notification

import (
	"context"
	"errors"
	"io"
	"slices"
	"testing"
)

func TestMentionsMatchesWholeLogin(t *testing.T) {
	for _, tc := range []struct {
		name  string
		body  string
		login string
		want  bool
	}{
		{name: "exact", body: "@jnsgruk", login: "jnsgruk", want: true},
		{name: "team mention", body: "cc @Snapcrafters/Reviewers.", login: "snapcrafters/reviewers", want: true},
		{name: "different team", body: "@snapcrafters/reviewers-other", login: "snapcrafters/reviewers"},
		{name: "mixed case", body: "cc @JNSGRUK", login: "JnSgRuK", want: true},
		{name: "punctuation", body: "(@jnsgruk), please review.", login: "jnsgruk", want: true},
		{name: "sentence end", body: "Ask @jnsgruk.", login: "jnsgruk", want: true},
		{name: "hyphenated login", body: "@jnsgruk-other", login: "jnsgruk"},
		{name: "alphanumeric suffix", body: "@jnsgruk2", login: "jnsgruk"},
		{name: "underscore suffix", body: "@jnsgruk_other", login: "jnsgruk"},
		{name: "unrelated user", body: "@someone-else", login: "jnsgruk"},
		{name: "empty body", login: "jnsgruk"},
		{name: "empty login", body: "@someone"},
		{name: "embedded email", body: "contact someone@jnsgruk.example", login: "jnsgruk"},
		{name: "email local punctuation", body: "contact someone.@jnsgruk.example", login: "jnsgruk"},
		{name: "repeated at sign", body: "@@jnsgruk", login: "jnsgruk"},
		{name: "trailing at sign", body: "@jnsgruk@", login: "jnsgruk"},
		{name: "later exact mention", body: "@jnsgruk-other, then @jnsgruk", login: "jnsgruk", want: true},
		{name: "hyphenated exact login", body: "cc @some-user!", login: "some-user", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := mentions(tc.body, tc.login)
			if got != tc.want {
				t.Errorf("mentions(%q, %q) = %v, want %v", tc.body, tc.login, got, tc.want)
			}
		})
	}
}

type participationPage struct {
	count   int
	matched bool
	err     error
}

func TestParticipationScan(t *testing.T) {
	tests := []struct {
		name        string
		pages       []participationPage
		canceled    bool
		wantMatched bool
		wantErr     error
		wantPaths   []string
	}{
		{
			name:      "short first page",
			pages:     []participationPage{{count: 99}},
			wantPaths: []string{"comments?per_page=100"},
		},
		{
			name:      "full then empty",
			pages:     []participationPage{{count: 100}, {}},
			wantPaths: []string{"comments?per_page=100", "comments?per_page=100&page=2"},
		},
		{
			name:        "first page match",
			pages:       []participationPage{{count: 100, matched: true}},
			wantMatched: true,
			wantPaths:   []string{"comments?per_page=100"},
		},
		{
			name:        "later match",
			pages:       []participationPage{{count: 100}, {count: 1, matched: true}},
			wantMatched: true,
			wantPaths:   []string{"comments?per_page=100", "comments?per_page=100&page=2"},
		},
		{
			name:      "read failure",
			pages:     []participationPage{{err: io.ErrUnexpectedEOF}},
			wantErr:   io.ErrUnexpectedEOF,
			wantPaths: []string{"comments?per_page=100"},
		},
		{
			name:     "canceled before read",
			canceled: true,
			wantErr:  context.Canceled,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			if test.canceled {
				cancel()
			}

			var paths []string

			matched, err := scanParticipation(ctx, "comments", func(path string) (int, bool, error) {
				index := len(paths)
				paths = append(paths, path)

				if index >= len(test.pages) {
					return 0, false, io.ErrUnexpectedEOF
				}

				page := test.pages[index]

				return page.count, page.matched, page.err
			})
			if matched != test.wantMatched {
				t.Errorf("matched = %t, want %t", matched, test.wantMatched)
			}

			if !errors.Is(err, test.wantErr) {
				t.Errorf("scan error = %v, want %v", err, test.wantErr)
			}

			if !slices.Equal(paths, test.wantPaths) {
				t.Errorf("paths = %v, want %v", paths, test.wantPaths)
			}
		})
	}
}

func TestParticipationBoundCannotProveAbsence(t *testing.T) {
	pages := 0

	matched, err := scanParticipation(t.Context(), "comments", func(string) (int, bool, error) {
		pages++

		return 100, false, nil
	})
	if matched || pages != 100 || !errors.Is(err, ErrPageLimit) {
		t.Fatalf("matched = %t, pages = %d, error = %v", matched, pages, err)
	}
}
