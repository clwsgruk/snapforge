package github

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
	"hegel.dev/go/hegel"
)

func TestRawContentsFetchesTheFileAtTheRef(t *testing.T) {
	t.Parallel()

	server, requests := newTokenTestServer(t, func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(writer, `{"schema_version":1}`) // A failed write fails the comparison below.
	})
	client := newTokenTestClient(t, server, "")

	contents, err := client.RawContents(t.Context(), "clwsgruk/snapforge", "dashboard.json", "0123456789abcdef0123456789abcdef01234567")
	if err != nil {
		t.Fatalf("RawContents(): %v", err)
	}

	if string(contents) != `{"schema_version":1}` {
		t.Errorf("contents = %q, want the served bytes", contents)
	}

	request := <-requests
	if request.accept != "application/vnd.github.raw" {
		t.Errorf("Accept = %q, want the raw media type", request.accept)
	}

	if request.authorization != "token installation-token" {
		t.Errorf("Authorization = %q, want the explicit token", request.authorization)
	}

	want := "/repos/clwsgruk/snapforge/contents/dashboard.json?ref=0123456789abcdef0123456789abcdef01234567"
	if request.path != want {
		t.Errorf("path = %q, want %q", request.path, want)
	}
}

func TestRawContentsPreservesNegotiatedBinaryAndTextBytes(t *testing.T) {
	var archive bytes.Buffer

	w := zip.NewWriter(&archive)

	member, err := w.CreateHeader(&zip.FileHeader{Name: "observation.json", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := member.Write([]byte(`{"repository":"snapcrafters/example"}`)); err != nil {
		t.Fatal(err)
	}

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	for path, payload := range map[string][]byte{
		"runs/42/attempts/1/scan/observations.zip":     archive.Bytes(),
		"operations/op-1/evidence/evt-1/candidate.zip": {0x50, 0x4b, 0x03, 0x04, 0xff, 0x00, 0x1b, 0xee},
		"runs/42/attempts/1/scan/envelope.json":        []byte("  {\"event_id\":\"evt-ü\"}\n"),
	} {
		t.Run(path, func(t *testing.T) {
			server, _ := newTokenTestServer(t, func(w http.ResponseWriter, request *http.Request) {
				// The Contents API echoes Accept with a UTF-8 charset even for binary data.
				w.Header().Set("Content-Type", request.Header.Get("Accept")+"; charset=utf-8")
				_, _ = w.Write(payload)
			})
			client := newTokenTestClient(t, server, "")
			limit := int64(len(payload))

			got, err := client.RawContentsBounded(t.Context(), "clwsgruk/snapforge", path, "data", limit)
			if err != nil || !bytes.Equal(got, payload) {
				t.Fatalf("raw contents changed under negotiated charset: got %x, want %x, err %v", got, payload, err)
			}

			if got, err := client.RawContentsBounded(t.Context(), "clwsgruk/snapforge", path, "data", limit-1); !errors.Is(err, errRawContentsTooLarge) || got != nil {
				t.Fatalf("raw contents exceeded byte limit: size %d, err %v", len(got), err)
			}
		})
	}
}

func TestRawContentsReportsHTTPErrors(t *testing.T) {
	t.Parallel()

	server, _ := newTokenTestServer(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(writer, `{"message":"Not Found"}`) // The status alone is asserted.
	})
	client := newTokenTestClient(t, server, "")

	_, err := client.RawContents(t.Context(), "clwsgruk/snapforge", "dashboard.json", "data")

	var httpErr *api.HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusNotFound {
		t.Fatalf("RawContents() error = %v, want a 404 HTTPError", err)
	}
}

func TestRawContentsRejectsOversizedFiles(t *testing.T) {
	t.Parallel()

	server, _ := newTokenTestServer(t, func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = io.Copy(writer, &repeatedLogReader{remaining: RawContentsLimit + 1}) // A short write is not an oversized file.
	})
	client := newTokenTestClient(t, server, "")

	_, err := client.RawContents(t.Context(), "clwsgruk/snapforge", "dashboard.json", "data")
	if !errors.Is(err, errRawContentsTooLarge) {
		t.Fatalf("RawContents() error = %v, want %v", err, errRawContentsTooLarge)
	}
}

func TestRawContentsRequiresAnExplicitTokenClient(t *testing.T) {
	t.Parallel()

	_, err := (&Client{}).RawContents(t.Context(), "clwsgruk/snapforge", "dashboard.json", "data")
	if !errors.Is(err, errRawContentsUnavailable) {
		t.Fatalf("RawContents() error = %v, want %v", err, errRawContentsUnavailable)
	}
}

var (
	repositoryNames = hegel.Filter(hegel.FromRegex(`[A-Za-z0-9](?:[A-Za-z0-9-]{0,17}[A-Za-z0-9])?/[A-Za-z0-9_.-]{1,20}`, true), func(value string) bool {
		_, name, _ := strings.Cut(value, "/")

		return name != "." && name != ".."
	})
	pathSegments = hegel.Filter(hegel.Text().MinSize(1).MaxSize(12).ExcludeCharacters("/"), func(segment string) bool {
		return segment != "." && segment != ".."
	})
)

// TestRawContentsPathEscapesEveryComponent checks that any valid repository,
// relative path and ref produce an endpoint that decodes back to exactly
// those components, so no path segment or ref can change the request.
func TestRawContentsPathEscapesEveryComponent(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		repository := hegel.Draw(ht, repositoryNames)
		segments := hegel.Draw(ht, hegel.Lists(pathSegments).MinSize(1).MaxSize(5))
		ref := hegel.Draw(ht, hegel.Text().MinSize(1).MaxSize(40))

		endpoint, err := rawContentsPath(repository, strings.Join(segments, "/"), ref)
		if err != nil {
			ht.Fatalf("rawContentsPath(%q, %q, %q): %v", repository, segments, ref, err)
		}

		parsed, err := url.Parse("https://api.github.com/" + endpoint)
		if err != nil {
			ht.Fatalf("parse endpoint %q: %v", endpoint, err)
		}

		want := "/repos/" + repository + "/contents/" + strings.Join(segments, "/")
		if parsed.Path != want || parsed.Query().Get("ref") != ref || len(parsed.Query()) != 1 || parsed.Fragment != "" {
			ht.Fatalf("endpoint %q decodes to path %q query %v, want %q ref %q", endpoint, parsed.Path, parsed.Query(), want, ref)
		}
	})
}

// TestRawContentsPathRejectsInvalidRepositorySegments checks owner/name
// syntax independently of path escaping, including the ../.. review finding.
func TestRawContentsPathRejectsInvalidRepositorySegments(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		path := strings.Join(hegel.Draw(ht, hegel.Lists(pathSegments).MinSize(1).MaxSize(4)), "/")
		ref := hegel.Draw(ht, hegel.Text().MinSize(1).MaxSize(20))
		repositories := []string{
			"../..", "./repo", "owner/.", "owner/..", "owner//repo", "owner/repo/extra",
			"-owner/repo", "owner-/repo", "owner_name/repo", strings.Repeat("a", 40) + "/repo",
			"owner/" + strings.Repeat("r", 101),
		}

		for _, repository := range repositories {
			_, err := rawContentsPath(repository, path, ref)
			if !errors.Is(err, errInvalidContentsRequest) {
				ht.Fatalf("rawContentsPath(%q, %q, %q) error = %v, want an invalid request", repository, path, ref, err)
			}
		}
	})
}

// TestRawContentsPathRejectsInvalidRequests checks that a path with an empty,
// current or parent segment, an invalid repository or an empty ref is
// rejected before any request is made.
func TestRawContentsPathRejectsInvalidRequests(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		repository := hegel.Draw(ht, repositoryNames)
		segments := hegel.Draw(ht, hegel.Lists(pathSegments).MaxSize(4))
		ref := hegel.Draw(ht, hegel.Text().MinSize(1).MaxSize(20))

		switch hegel.Draw(ht, hegel.Integers(0, 2)) {
		case 0:
			bad := hegel.Draw(ht, hegel.SampledFrom([]string{"", ".", ".."}))
			at := hegel.Draw(ht, hegel.Integers(0, len(segments)))
			segments = append(segments[:at], append([]string{bad}, segments[at:]...)...)
		case 1:
			repository = hegel.Draw(ht, hegel.Filter(hegel.Text().MaxSize(40), func(value string) bool {
				return !validContentsRepository(value)
			}))
		default:
			ref = ""
		}

		_, err := rawContentsPath(repository, strings.Join(segments, "/"), ref)
		if !errors.Is(err, errInvalidContentsRequest) {
			ht.Fatalf("rawContentsPath(%q, %q, %q) error = %v, want an invalid request", repository, segments, ref, err)
		}
	})
}
