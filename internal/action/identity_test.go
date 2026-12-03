package action

import (
	"errors"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/notification"
)

func TestNewNormalizesLogin(t *testing.T) {
	for _, tc := range []struct {
		name      string
		login     string
		github    GitHub
		wantLogin string
		wantErr   error
	}{
		{name: "lowercase", login: "jnsgruk", github: &fakeGitHub{}, wantLogin: "jnsgruk"},
		{name: "uppercase", login: "JNSGRUK", github: &fakeGitHub{}, wantLogin: "jnsgruk"},
		{name: "leading at sign", login: "@JNSGRUK", github: &fakeGitHub{}, wantLogin: "jnsgruk"},
		{name: "surrounding whitespace", login: " \t@JNSGRUK\n", github: &fakeGitHub{}, wantLogin: "jnsgruk"},
		{name: "empty", github: &fakeGitHub{}, wantErr: errMissingNotificationDependencies},
		{name: "whitespace", login: " \t\n", github: &fakeGitHub{}, wantErr: errMissingNotificationDependencies},
		{name: "bare at sign", login: "@", github: &fakeGitHub{}, wantErr: errMissingNotificationDependencies},
		{name: "at sign and whitespace", login: " @ \t", github: &fakeGitHub{}, wantErr: errMissingNotificationDependencies},
		{name: "missing gateway", login: "jnsgruk", wantErr: errMissingNotificationDependencies},
	} {
		t.Run(tc.name, func(t *testing.T) {
			notifier, err := newNotifier(tc.github, tc.login)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("New error = %v, want %v", err, tc.wantErr)
			}

			if tc.wantErr != nil {
				if notifier != nil {
					t.Error("New returned a notifier with an invalid dependency")
				}

				return
			}

			if notifier.login != tc.wantLogin {
				t.Errorf("stored login = %q, want %q", notifier.login, tc.wantLogin)
			}
		})
	}
}

func TestNotifyUsesNormalizedLoginAndWholeMentions(t *testing.T) {
	for _, tc := range []struct {
		name        string
		item        string
		comments    string
		wantWritten bool
	}{
		{
			name:     "normalized author",
			item:     `{"created_at":"2026-09-01T00:00:00Z","user":{"login":"JNSGRUK"}}`,
			comments: `[]`,
		},
		{
			name:     "exact body mention",
			item:     `{"created_at":"2026-09-01T00:00:00Z","body":"cc @jnsgruk!"}`,
			comments: `[]`,
		},
		{
			name:        "longer body login",
			item:        `{"created_at":"2026-09-01T00:00:00Z","body":"cc @jnsgruk-other"}`,
			comments:    `[]`,
			wantWritten: true,
		},
		{
			name:     "exact comment mention",
			item:     `{"created_at":"2026-09-01T00:00:00Z"}`,
			comments: `[{"body":"cc @JNSGRUK!"}]`,
		},
		{
			name:        "longer comment login",
			item:        `{"created_at":"2026-09-01T00:00:00Z"}`,
			comments:    `[{"body":"cc @jnsgruk-other"}]`,
			wantWritten: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			endpoint := "repos/snapcrafters/example/issues/42"
			github := &fakeGitHub{responses: map[string]string{
				endpoint:                            tc.item,
				endpoint + "/comments?per_page=100": tc.comments,
			}}

			notifier, err := newNotifier(github, " \t@JNSGRUK \n")
			if err != nil {
				t.Fatalf("New: %v", err)
			}

			notifier.now = func() time.Time { return time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC) }

			written, err := notifier.postFYI(t.Context(), notification.Candidate{Repository: "snapcrafters/example", Number: 42, Kind: "issue"})
			if err != nil {
				t.Fatalf("postFYI: %v", err)
			}

			if written != tc.wantWritten {
				t.Errorf("written = %v, want %v", written, tc.wantWritten)
			}

			wantPosts := 0
			if tc.wantWritten {
				wantPosts = 1
			}

			if len(github.posts) != wantPosts {
				t.Fatalf("post count = %d, want %d", len(github.posts), wantPosts)
			}

			if tc.wantWritten {
				body, ok := github.posts[0].body.(map[string]string)
				if !ok {
					t.Fatalf("post body type = %T, want map[string]string", github.posts[0].body)
				}

				if body["body"] != "FYI @jnsgruk" {
					t.Errorf("post body = %q, want FYI @jnsgruk", body["body"])
				}
			}
		})
	}
}
