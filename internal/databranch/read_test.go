package databranch_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"hegel.dev/go/hegel"
)

type client struct {
	get func(string, any) error
	raw func(string, string, string) ([]byte, error)
}

func (c client) Get(_ context.Context, path string, target any) error {
	return c.get(path, target)
}

func (c client) RawContents(_ context.Context, repository, path, ref string) ([]byte, error) {
	return c.raw(repository, path, ref)
}

func TestReadPinnedBindsPublisherIdentityAndContentToCommit(t *testing.T) {
	data, err := os.ReadFile("../../fixtures/snapshot/dashboard.json")
	if err != nil {
		t.Fatalf("read dashboard fixture: %v", err)
	}

	const (
		sha        = "0123456789abcdef0123456789abcdef01234567"
		repository = "clwsgruk/snapforge"
	)

	reader := databranch.Reader{Repository: repository}
	cases := []struct {
		name        string
		from        string
		to          string
		wantFailure bool
	}{
		{name: "publisher"},
		{name: "author ID", from: "363120791,", to: "12345,"},
		{name: "author login", from: "\"login\":\"snapforge-publisher[bot]\"", to: "\"login\":\"different[bot]\""},
		{name: "author type", from: "\"Bot\"", to: "\"User\""},
		{name: "author email", from: "@users.noreply.github.com", to: "@example.com"},
		{name: "committer ID", from: "19864447,", to: "12345,"},
		{name: "committer login", from: "web-flow", to: "different"},
		{name: "committer type", from: "\"User\"", to: "\"Bot\""},
		{name: "committer email", from: "\"noreply@github.com\"", to: "\"example@github.com\""},
		{name: "signature", from: "true", to: "false"},
		{name: "wrong commit returned", from: sha, to: strings.Repeat("b", 40), wantFailure: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const metadata = `{
				"sha":"0123456789abcdef0123456789abcdef01234567",
				"commit":{
					"author":{"email":"363120791+snapforge-publisher[bot]@users.noreply.github.com"},
					"committer":{"email":"noreply@github.com"},
					"verification":{"verified":true}
				},
				"author":{"id":363120791,"login":"snapforge-publisher[bot]","type":"Bot"},
				"committer":{"id":19864447,"login":"web-flow","type":"User"}
			}`

			fake := client{
				get: func(path string, target any) error {
					if path != "repos/"+repository+"/commits/"+sha {
						t.Fatalf("commit metadata requested from %q", path)
					}

					response := metadata
					if tc.from != "" {
						response = strings.Replace(response, tc.from, tc.to, 1)
					}

					return json.Unmarshal([]byte(response), target)
				},
				raw: func(repo, path, ref string) ([]byte, error) {
					if tc.wantFailure {
						t.Fatal("fetched snapshot after commit identity mismatch")
					}

					if repo != repository || path != "dashboard.json" || ref != sha {
						t.Fatalf("raw snapshot requested from %s/%s at %s", repo, path, ref)
					}

					return data, nil
				},
			}

			revision, err := reader.ReadPinned(t.Context(), fake, sha)
			if tc.wantFailure {
				if err == nil {
					t.Fatal("accepted a different commit from GitHub")
				}

				return
			}

			if err != nil {
				t.Fatalf("read revision: %v", err)
			}

			if revision.SHA != sha || revision.Dashboard.SchemaVersion == "" {
				t.Fatalf("unexpected pinned revision: SHA %q, snapshot schema %q", revision.SHA, revision.Dashboard.SchemaVersion)
			}

			if wantTrusted := tc.from == ""; revision.Trusted != wantTrusted || (revision.TrustWarning == "") != wantTrusted {
				t.Fatalf("trusted = %t (warning %q), want %t", revision.Trusted, revision.TrustWarning, wantTrusted)
			}
		})
	}
}

func TestResolveRequiresFullCommitSHA(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		head := hegel.Draw(ht, hegel.FromRegex(`[A-Fa-f0-9]{40}`, true))
		reader := databranch.Reader{Repository: "clwsgruk/snapforge", StateRef: "refs/heads/data ?audit"}
		objectType := "commit"
		responseSHA := head

		mutation := hegel.Draw(ht, hegel.Integers(0, 3))
		switch mutation {
		case 1:
			responseSHA = head[:39]
		case 2:
			responseSHA = head[:39] + "z"
		case 3:
			objectType = "blob"
		}

		fake := client{get: func(path string, target any) error {
			if want := "repos/clwsgruk/snapforge/git/ref/heads/data%20%3Faudit"; path != want {
				ht.Fatalf("ref request = %q, want %q", path, want)
			}

			data, err := json.Marshal(map[string]map[string]string{"object": {"type": objectType, "sha": responseSHA}})
			if err != nil {
				return err
			}

			return json.Unmarshal(data, target)
		}}

		sha, err := reader.Resolve(t.Context(), fake)
		if mutation != 0 {
			if err == nil || sha != "" {
				ht.Fatalf("resolved malformed %s SHA %q", objectType, responseSHA)
			}

			return
		}

		if err != nil || sha != strings.ToLower(head) {
			ht.Fatalf("resolve %q got %q, error %v", head, sha, err)
		}
	})
}
