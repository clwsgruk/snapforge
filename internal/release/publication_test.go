package release

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/cli/go-gh/v2/pkg/api"
)

func TestBindReleaseTagReconcilesAmbiguousCreate(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, boundRevision string
		createErr, want     error
	}{
		{name: "successful creation", boundRevision: fixtureSource.Revision},
		{name: "response lost", boundRevision: fixtureSource.Revision, createErr: errTransport},
		{name: "concurrent matching create", boundRevision: fixtureSource.Revision, createErr: &api.HTTPError{StatusCode: http.StatusUnprocessableEntity}},
		{name: "wrong revision", boundRevision: strings.Repeat("b", 40), want: errTagConflict},
		{name: "missing after creation", want: errTagMissing},
		{name: "failed with no creation", createErr: errTransport, want: errTransport},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			verifyTagBinding(t, tc.boundRevision, tc.createErr, tc.want)
		})
	}
}

func verifyTagBinding(t *testing.T, boundRevision string, createErr, want error) {
	t.Helper()

	var requests []string

	client := githubFixture{
		get: func(path string, out any) error {
			requests = append(requests, "GET "+path)
			if len(requests) == 1 || boundRevision == "" {
				return &api.HTTPError{StatusCode: http.StatusNotFound}
			}

			return copyJSON(t, out, tagFixture(boundRevision))
		},
		do: func(method, path string, body any) error {
			requests = append(requests, method+" "+path)

			var request map[string]string
			if err := copyJSON(t, &request, body); err != nil {
				t.Fatalf("decode POST body: %v", err)
			}

			if request["ref"] != "refs/tags/"+fixtureSource.Tag || request["sha"] != fixtureSource.Revision {
				t.Errorf("create tag body = %v", request)
			}

			return createErr
		},
	}

	if err := fixtureSource.bindTag(t.Context(), client); !errors.Is(err, want) {
		t.Fatalf("bind tag returned %v, want %v", err, want)
	}

	getTag := "GET " + fixtureSource.path("/git/ref/tags/"+fixtureSource.Tag)
	expected := []string{getTag, "POST " + fixtureSource.path("/git/refs"), getTag}

	if !slices.Equal(requests, expected) {
		t.Errorf("tag requests = %v, want %v", requests, expected)
	}
}

func TestPublicationRecoversOnlyExactCompletedRelease(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		change func(*map[string]any)
		want   error
	}{
		{name: "completed release after lost response"},
		{name: "partial draft", change: setReleaseField("draft", true), want: errDraft},
		{name: "partial published release", change: setReleaseField("assets", []any{}), want: errMismatch},
		{name: "prerelease", change: setReleaseField("prerelease", true), want: errMismatch},
		{name: "wrong digest", change: func(record *map[string]any) {
			assets := (*record)["assets"].([]map[string]string)
			assets[0]["digest"] = "sha256:" + strings.Repeat("b", 64)
		}, want: errMismatch},
		{name: "tag absent", change: setReleaseField("tag_name", "v2.0.0"), want: errReleaseMissing},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				verifyPublication(t, tc.change, tc.want)
			})
		})
	}
}

func verifyPublication(t *testing.T, change func(*map[string]any), want error) {
	t.Helper()

	root, _ := artifactFixture(t)
	if err := fixtureSource.Assemble(root, dashboardImage, agentImage); err != nil {
		t.Fatalf("assemble release fixture: %v", err)
	}

	expected, err := fixtureSource.expectedAssets(root)
	if err != nil {
		t.Fatalf("hash release fixture: %v", err)
	}

	record := publishedFixture(expected)
	if change != nil {
		change(&record)
	}

	client := githubFixture{get: func(path string, out any) error {
		switch path {
		case fixtureSource.path("/releases/tags/" + fixtureSource.Tag):
			return &api.HTTPError{StatusCode: http.StatusNotFound}
		case fixtureSource.path("/releases?per_page=100&page=1"):
			return copyJSON(t, out, []any{record})
		case fixtureSource.path("/git/ref/tags/" + fixtureSource.Tag):
			return copyJSON(t, out, tagFixture(fixtureSource.Revision))
		default:
			t.Fatalf("unexpected reconciliation request %s", path)

			return nil
		}
	}}

	if err := fixtureSource.VerifyPublication(t.Context(), client, root); !errors.Is(err, want) {
		t.Fatalf("verify published result = %v, want %v", err, want)
	}

	if want == nil || errors.Is(want, errDraft) || errors.Is(want, errMismatch) {
		if publish, err := fixtureSource.PreparePublication(t.Context(), client, root); publish || !errors.Is(err, want) {
			t.Errorf("existing publication returns publish=%v err=%v, want false, %v", publish, err, want)
		}
	}
}

func setReleaseField(key string, value any) func(*map[string]any) {
	return func(record *map[string]any) {
		(*record)[key] = value
	}
}

func publishedFixture(expected map[string]string) map[string]any {
	assets := make([]map[string]string, 0, len(expected))
	for name, digest := range expected {
		assets = append(assets, map[string]string{"name": name, "state": "uploaded", "digest": "sha256:" + digest})
	}

	return map[string]any{
		"id": 42, "tag_name": fixtureSource.Tag, "draft": false, "prerelease": false, "assets": assets,
	}
}

func tagFixture(revision string) any {
	return map[string]any{
		"ref":    "refs/tags/" + fixtureSource.Tag,
		"object": map[string]string{"type": "commit", "sha": revision},
	}
}

func TestMissingPublicationCannotBindTagAfterLookupError(t *testing.T) {
	t.Parallel()

	root, _ := artifactFixture(t)

	if err := fixtureSource.Assemble(root, dashboardImage, agentImage); err != nil {
		t.Fatalf("assemble release fixture: %v", err)
	}

	client := githubFixture{get: func(path string, out any) error {
		if path == fixtureSource.path("/releases/tags/"+fixtureSource.Tag) {
			return &api.HTTPError{StatusCode: http.StatusNotFound}
		}

		if path != fixtureSource.path("/releases?per_page=100&page=1") {
			t.Fatalf("unexpected request after lookup failure %s", path)
		}

		return json.Unmarshal([]byte("null"), out)
	}}

	if publish, err := fixtureSource.PreparePublication(t.Context(), client, root); publish || !errors.Is(err, errResponse) {
		t.Errorf("malformed publication lookup returns publish=%v err=%v, want false, response error", publish, err)
	}
}

func TestConfirmReleaseWaitsForExactTagReadback(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		root, _ := artifactFixture(t)
		if err := fixtureSource.Assemble(root, dashboardImage, agentImage); err != nil {
			t.Fatalf("assemble release fixture: %v", err)
		}

		expected, err := fixtureSource.expectedAssets(root)
		if err != nil {
			t.Fatalf("hash release fixture: %v", err)
		}

		var publishedReads, listReads int

		client := githubFixture{get: func(path string, out any) error {
			switch path {
			case fixtureSource.path("/releases/tags/" + fixtureSource.Tag):
				publishedReads++
				if publishedReads == 1 {
					return &api.HTTPError{StatusCode: http.StatusNotFound}
				}

				return copyJSON(t, out, publishedFixture(expected))
			case fixtureSource.path("/releases?per_page=100&page=1"):
				listReads++

				return copyJSON(t, out, []any{})
			case fixtureSource.path("/git/ref/tags/" + fixtureSource.Tag):
				return copyJSON(t, out, tagFixture(fixtureSource.Revision))
			default:
				t.Fatalf("unexpected reconciliation request %s", path)

				return nil
			}
		}}
		if err := fixtureSource.VerifyPublication(t.Context(), client, root); err != nil {
			t.Fatalf("confirm initially missing release: %v", err)
		}

		if publishedReads != 2 || listReads != 1 {
			t.Errorf("read exact tag %d times and release list %d times, want 2 and 1", publishedReads, listReads)
		}
	})
}

func TestConfirmReleaseDoesNotRetryAPIOrDraftFailures(t *testing.T) {
	t.Parallel()

	for _, expected := range []error{errTransport, errDraft, errMismatch} {
		attempts := 0

		err := waitForPublication(t.Context(), func() error {
			attempts++

			return expected
		})
		if !errors.Is(err, expected) || attempts != 1 {
			t.Errorf("confirmation = %v after %d attempts, want %v once", err, attempts, expected)
		}
	}
}
