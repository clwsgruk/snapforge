package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
	"hegel.dev/go/hegel"
)

var fixtureSource = Source{
	Repository: "clwsgruk/snapforge",
	Revision:   strings.Repeat("a", 40),
	Tag:        "v1.2.3",
}

var errTransport = errors.New("request connection closed")

type githubFixture struct {
	get func(path string, out any) error
	do  func(method, path string, body any) error
}

func (f githubFixture) Get(_ context.Context, path string, target any) error {
	return f.get(path, target)
}

func (f githubFixture) Do(_ context.Context, method, path string, body any) error {
	return f.do(method, path, body)
}

func TestStableReleaseTag(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		part := hegel.Integers(0, 999999999)
		major, minor, patch := hegel.Draw(ht, part), hegel.Draw(ht, part), hegel.Draw(ht, part)
		source := fixtureSource
		source.Tag = fmt.Sprintf("v%d.%d.%d", major, minor, patch)

		if err := source.validate(); err != nil {
			ht.Fatalf("valid stable tag %q rejected: %v", source.Tag, err)
		}

		source.Tag += hegel.Draw(ht, hegel.SampledFrom([]string{"-rc.1", "+test", "\n", "/other", ".4"}))
		if err := source.validate(); !errors.Is(err, errCoordinates) {
			ht.Fatalf("invalid stable tag %q accepted: %v", source.Tag, err)
		}
	})
}

func TestExactPushCI(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, field, value string
		want               error
	}{
		{name: "successful push"},
		{name: "wrong SHA", field: "head_sha", value: strings.Repeat("b", 40), want: errCI},
		{name: "other branch", field: "head_branch", value: "main", want: errCI},
		{name: "dispatch", field: "event", value: "workflow_dispatch", want: errCI},
		{name: "in progress", field: "status", value: "in_progress", want: errCI},
		{name: "unsuccessful", field: "conclusion", value: "failure", want: errCI},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			client := readVerifyFixture(t, tc.field, tc.value, "", &api.HTTPError{StatusCode: http.StatusNotFound})
			if err := fixtureSource.Verify(t.Context(), client); !errors.Is(err, tc.want) {
				t.Errorf("verify release returned %v, want %v", err, tc.want)
			}
		})
	}
}

func TestReleaseLookupDistinguishesAbsenceFromFailure(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, payload string
		apiErr        error
		want          error
	}{
		{name: "absent", apiErr: &api.HTTPError{StatusCode: http.StatusNotFound}},
		{name: "permission", apiErr: &api.HTTPError{StatusCode: http.StatusForbidden}},
		{name: "limited", apiErr: &api.HTTPError{StatusCode: http.StatusTooManyRequests}},
		{name: "connection error", apiErr: errTransport},
		{name: "already published", payload: `{"id":1,"tag_name":"v1.2.3","draft":false,"prerelease":false}`, want: errReleaseExists},
		{name: "malformed record", payload: `{"id":1,"tag_name":"v1.2.3"}`, want: errResponse},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			want := tc.want
			if tc.apiErr != nil && !hasStatus(tc.apiErr, http.StatusNotFound) {
				want = tc.apiErr
			}

			client := readVerifyFixture(t, "", "", tc.payload, tc.apiErr)
			if err := fixtureSource.Verify(t.Context(), client); !errors.Is(err, want) {
				t.Errorf("verify release returned %v, want %v", err, want)
			}
		})
	}
}

func readVerifyFixture(t *testing.T, field, value, payload string, releaseErr error) githubFixture {
	t.Helper()

	return githubFixture{get: func(path string, out any) error {
		endpoint, raw, _ := strings.Cut(path, "?")
		switch endpoint {
		case fixtureSource.path("/actions/workflows/ci.yml/runs"):
			assertCIQuery(t, raw)

			run := map[string]any{
				"id": 42, "head_sha": fixtureSource.Revision, "head_branch": branch,
				"event": "push", "status": "completed", "conclusion": "success",
				"repository": map[string]string{"full_name": fixtureSource.Repository},
			}
			if field != "" {
				run[field] = value
			}

			return copyJSON(t, out, map[string]any{"workflow_runs": []any{run}})
		case fixtureSource.path("/git/ref/tags/" + fixtureSource.Tag):
			return &api.HTTPError{StatusCode: http.StatusNotFound}
		case fixtureSource.path("/releases/tags/" + fixtureSource.Tag):
			if releaseErr != nil {
				return releaseErr
			}

			return json.Unmarshal([]byte(payload), out)
		default:
			t.Fatalf("unexpected GitHub request %s", path)

			return nil
		}
	}}
}

func assertCIQuery(t *testing.T, raw string) {
	t.Helper()

	query, err := url.ParseQuery(raw)
	if err != nil || query.Get("head_sha") != fixtureSource.Revision || query.Get("branch") != branch ||
		query.Get("event") != "push" || query.Get("status") != "success" {
		t.Fatalf("unexpected push CI query %q (%v)", raw, err)
	}
}

func copyJSON(t *testing.T, out, value any) error {
	t.Helper()

	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}

	return json.Unmarshal(data, out)
}
