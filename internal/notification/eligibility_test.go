package notification

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
)

type conversation map[string]string

func (c conversation) Get(_ context.Context, path string, target any) error {
	data, ok := c[path]
	if !ok {
		return io.ErrUnexpectedEOF
	}

	return json.Unmarshal([]byte(data), target)
}

func TestEligibleChecksCreationTimeAndParticipation(t *testing.T) {
	const (
		issue   = "repos/other/repo/issues/1"
		created = `"created_at":"2026-09-01T00:00:00Z","state":"open"`
	)

	threshold := time.Date(2026, time.September, 1, 0, 0, 0, 0, time.UTC).Add(operation.FYICooldown)

	candidate := Candidate{Repository: "other/repo", Number: 1, Kind: "issue"}
	if candidate.FYIBody() != "FYI @jnsgruk" {
		t.Fatalf("wrong recipient %q", candidate.FYIBody())
	}

	for _, tc := range []struct {
		name, fields string
		offset       time.Duration
		want         bool
	}{
		{"missing creation date", `"state":"open"`, 0, false},
		{"future date", created, -operation.FYICooldown - time.Second, false},
		{"before cooldown", created, -time.Nanosecond, false},
		{"at cooldown", created, 0, true},
		{"author", created + `,"user":{"login":"JNSGRUK"}`, 0, false},
		{"assigned", created + `,"assignees":[{"login":"jnsgruk"}]`, 0, false},
		{"mentioned", created + `,"body":"cc @jnsgruk."`, 0, false},
		{"different login", created + `,"body":"cc @jnsgruk-other"`, 0, true},
		{"pull request", created + `,"pull_request":{}`, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := conversation{issue: "{" + tc.fields + "}", issue + "/comments?per_page=100": "[]"}

			eligible, err := Eligible(t.Context(), data, candidate, threshold.Add(tc.offset))
			if err != nil || eligible != tc.want {
				t.Fatalf("eligible = %t, err = %v", eligible, err)
			}
		})
	}
}

func TestEligibleRequiresCompletePullRequestConversation(t *testing.T) {
	const (
		issue     = "repos/snapcrafters/repo/issues/1"
		pull      = "repos/snapcrafters/repo/pulls/1"
		reviewers = pull + "/requested_reviewers"
		reviews   = pull + "/reviews?per_page=100"
		comments  = issue + "/comments?per_page=100"
		inline    = pull + "/comments?per_page=100"
	)

	candidate := Candidate{Repository: "snapcrafters/repo", Number: 1, Kind: "pull-request"}
	now := time.Date(2026, time.September, 10, 0, 0, 0, 0, time.UTC)

	data := conversation{issue: `{"created_at":"2026-09-01T00:00:00Z"}`, pull: `{"state":"open","merged":false}`, reviewers: "{}", reviews: "[]", comments: "[]", inline: "[]"}
	if ok, err := Eligible(t.Context(), data, candidate, now); !ok || err != nil {
		t.Fatalf("eligible = %t, error = %v", ok, err)
	}

	for _, path := range []string{issue, pull, comments, reviewers, reviews, inline} {
		response := data[path]
		delete(data, path)

		if ok, err := Eligible(t.Context(), data, candidate, now); ok || !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("missing %s: eligible = %t, error = %v", path, ok, err)
		}

		data[path] = response
	}

	data[reviewers] = `{"users":[{"login":"jnsgruk"}]}`
	if ok, err := Eligible(t.Context(), data, candidate, now); ok || err != nil {
		t.Fatalf("requested: eligible = %t, error = %v", ok, err)
	}

	data[reviewers] = "{}"

	for _, path := range []string{comments, reviews, inline} {
		data[path] = "[" + strings.Repeat("{},", 99) + "{}]"

		data[path+"&page=2"] = `[{"body":"cc @Snapcrafters/Reviewers"}]`
		if ok, err := Eligible(t.Context(), data, candidate, now); ok || err != nil {
			t.Errorf("later mention on %s: eligible = %t, error = %v", path, ok, err)
		}

		data[path] = "[]"
	}
}

func TestInvalidCandidatesNeverRead(t *testing.T) {
	for _, candidate := range []Candidate{{"", 1, "issue"}, {"owner/repo", 0, "issue"}, {"owner/repo", 1, "unknown"}} {
		if ok, err := Eligible(t.Context(), conversation{}, candidate, time.Time{}); ok || !errors.Is(err, ErrInvalidCandidate) {
			t.Errorf("candidate %+v: eligible = %t, err = %v", candidate, ok, err)
		}
	}
}
