package actionpins

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
	"hegel.dev/go/hegel"
)

const testSHA = "aabbccddeeff00112233445566778899aabbccdd"

type getFunc func(context.Context, string, any) error

func (g getFunc) Get(ctx context.Context, path string, target any) error {
	return g(ctx, path, target)
}

func TestCheckDiscoversWorkflowAndCompositeUses(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, root, ".github/workflows/ci.yaml", `
jobs:
  declare: &base
    steps:
      - 'uses': "Example/Build/install@`+testSHA+`"
      - run: "echo 'uses: not/an/action@v1'"
      - uses: ./.github/actions/outer/
  alias: *base
  reusable:
    uses: Example/Build/.github/workflows/build.yaml@`+testSHA+`
  local-reusable:
    uses: ./.github/workflows/reused.yml
`)
	writeFixture(t, root, ".github/workflows/reused.yml", `
jobs:
  build:
    steps:
      - uses: example/build@`+testSHA+`
`)
	writeFixture(t, root, ".github/actions/outer/action.yaml", `
runs:
  using: composite
  steps:
    - uses: $/tools/actions/inner
`)
	writeFixture(t, root, "tools/actions/inner/action.yml", `
runs:
  using: composite
  steps:
    - uses: example/inner@`+testSHA+`
    - uses: docker://ghcr.io/example/inner@sha256:`+strings.Repeat("c", 64))
	writeFixture(t, root, ".github/actions/nested/unused/action.yaml", `
runs:
  using: composite
  steps:
    - uses: example/unused@`+testSHA)

	counts := map[string]int{}
	client := getFunc(func(_ context.Context, path string, target any) error {
		counts[path]++
		target.(*commitResponse).SHA = testSHA

		return nil
	})

	if err := Check(t.Context(), root, client); err != nil {
		t.Fatalf("check fixture pins: %v", err)
	}

	for _, repo := range []string{"build", "inner", "unused"} {
		if count := counts["repos/example/"+repo+"/commits/"+testSHA]; count != 1 {
			t.Errorf("verification calls for %s = %d, want 1", repo, count)
		}
	}

	if len(counts) != 3 {
		t.Errorf("verified repositories = %d, want 3", len(counts))
	}
}

func TestCheckReportsEveryUnpinnedReferenceAtItsLocation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, root, ".github/workflows/ci.yaml", `jobs:
  pin:
    steps:
      - 'uses': 'example/build@v1'
      - uses: docker://ghcr.io/example/build:stable
  reuse:
    uses: example/build/.github/workflows/check.yml@main`)
	writeFixture(t, root, ".github/actions/install/action.yml", `runs:
  using: composite
  steps:
    - uses: example/install@main`)

	err := Check(t.Context(), root, unexpectedGitHub(t))
	if err == nil {
		t.Fatal("unpinned dependencies passed")
	}

	for _, location := range []string{
		`".github/workflows/ci.yaml":4`, `".github/workflows/ci.yaml":5`,
		`".github/workflows/ci.yaml":7`, `".github/actions/install/action.yml":4`,
	} {
		if !strings.Contains(err.Error(), location) {
			t.Errorf("pin report missing %s: %v", location, err)
		}
	}
}

func TestCheckSeparatesUnresolvedCommitsFromVerificationFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		code int
		sha  string
		want string
	}{
		{name: "not found", code: http.StatusNotFound, want: "does not resolve"},
		{name: "denied", code: http.StatusForbidden, want: "could not verify"},
		{name: "wrong commit", sha: strings.Repeat("6", 40), want: "different or missing commit SHA"},
		{name: "empty success", want: "different or missing commit SHA"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeFixture(t, root, ".github/workflows/ci.yml", "jobs:\n  once:\n    steps:\n      - uses: owner/repo@"+testSHA)

			client := getFunc(func(_ context.Context, _ string, target any) error {
				if tc.code != 0 {
					return &api.HTTPError{StatusCode: tc.code}
				}

				target.(*commitResponse).SHA = tc.sha

				return nil
			})

			err := Check(t.Context(), root, client)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), `".github/workflows/ci.yml":4`) {
				t.Fatalf("Check() = %v, want diagnostic containing %q and its source", err, tc.want)
			}
		})
	}
}

func TestCheckRejectsMissingUnsafeAndMalformedLocalMetadata(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, workflow, want string
		symlink              bool
	}{
		{name: "missing local action", workflow: "      - uses: ./.github/actions/missing", want: "no action.yml or action.yaml"},
		{name: "relative escape", workflow: "      - uses: ./../outside", want: "invalid local Actions path"},
		{name: "unresolved expression", workflow: "      - uses: ${{ inputs.action }}", want: "full commit SHA"},
		{name: "malformed metadata", workflow: "      - uses: {unclosed", want: "parse"},
		{name: "unsupported merge key", workflow: "      - <<: {uses: owner/repo@v1}", want: "YAML merge keys"},
		{name: "symlinked local directory", workflow: "      - uses: ./.github/actions/missing", want: "without symbolic links", symlink: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeFixture(t, root, ".github/workflows/ci.yml", "jobs:\n  once:\n    steps:\n"+tc.workflow)

			if tc.symlink {
				linkFixture(t, root)
			}

			err := Check(t.Context(), root, unexpectedGitHub(t))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Check() = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestParseGitHubPins(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		repo := hegel.Draw(ht, hegel.FromRegex(`[a-z0-9]{1,12}/[a-z0-9]{1,12}`, true))
		sha := hegel.Draw(ht, hegel.FromRegex(`[a-f0-9]{40}`, true))
		target := repo + "/" + hegel.Draw(ht, hegel.FromRegex(`[a-z0-9]{1,12}`, true))

		pin, err := parseGitHub(reference{value: target + "@" + sha})
		if err != nil || pin != (commit{repository: repo, sha: sha}) {
			ht.Fatalf("parse pinned action = %+v, %v", pin, err)
		}

		for _, invalid := range []reference{
			{value: target + "@" + sha[1:]},
			{value: target + "@" + sha + "@extra"},
			{value: target + "/../next@" + sha},
			{value: target + "?query@" + sha},
			{value: target + "@" + sha, workflow: true},
		} {
			if _, err := parseGitHub(invalid); err == nil {
				ht.Fatalf("accepted malformed pin %q", invalid.value)
			}
		}
	})
}

func unexpectedGitHub(t *testing.T) GitHub {
	t.Helper()

	return getFunc(func(_ context.Context, path string, _ any) error {
		t.Errorf("unexpected API lookup %q", path)

		return fmt.Errorf("verify %s: %w", path, errors.ErrUnsupported)
	})
}

func writeFixture(t *testing.T, root, name, content string) {
	t.Helper()

	filename := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(filename), 0o750); err != nil {
		t.Fatalf("make fixture directory: %v", err)
	}

	if err := os.WriteFile(filename, []byte(content), 0o600); err != nil {
		t.Fatalf("write fixture %s: %v", name, err)
	}
}

func linkFixture(t *testing.T, root string) {
	t.Helper()

	target := t.TempDir()
	writeFixture(t, target, "action.yml", "runs:\n  using: node24\n  main: index.js")

	directory := filepath.Join(root, ".github", "actions")
	if err := os.Mkdir(directory, 0o750); err != nil {
		t.Fatalf("make actions directory: %v", err)
	}

	if err := os.Symlink(target, filepath.Join(directory, "missing")); err != nil {
		t.Fatalf("make local action link: %v", err)
	}
}
