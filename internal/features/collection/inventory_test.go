package collection

import (
	"slices"
	"testing"
)

const liveTokenatorConfig = `
org: snapcrafters
repos:
  - name: alacritty
  - name: ffmpeg-2204-sdk
    snaps:
      - ffmpeg-2204
      - ffmpeg-2204-sdk
    tracks:
      - name: latest
        branch: 2204
        environment: 2204 Branch
  - name: jenkins
    tracks:
      - name: latest
        branch: candidate
        environment: Candidate Branch
      - name: lts
        branch: lts
        environment: LTS Branch
`

func TestParseTokenatorLiveFormat(t *testing.T) {
	config, problems := parseTokenatorConfig(liveTokenatorConfig)
	if len(problems) != 0 {
		t.Fatalf("unexpected parse problems: %v", problems)
	}

	if config.Organisation != "snapcrafters" || len(config.Repositories) != 3 {
		t.Fatalf("unexpected config: %#v", config)
	}

	if got := config.Repositories[0].Tracks; !slices.Equal(got, []tokenatorTrack{defaultTokenatorTrack}) {
		t.Fatalf("unexpected shorthand tracks: %#v", got)
	}

	if got := config.Repositories[1].Tracks[0].Branch; got != "2204" {
		t.Fatalf("numeric branch was not normalized: %q", got)
	}
}

func TestParseTokenatorRejectsLegacyShapes(t *testing.T) {
	for _, text := range []string{
		"- example\n",
		"repositories:\n  - name: example\n",
		"org: snapcrafters\nrepos:\n  - example\n",
		"org: snapcrafters\nrepos:\n  - example: {}\n",
		"org: snapcrafters\nrepos:\n  - repo: example\n",
		"org: snapcrafters\nrepos:\n  - name: example\n    tracks: [latest]\n",
	} {
		config, problems := parseTokenatorConfig(text)
		if len(config.Repositories) != 0 || len(problems) == 0 {
			t.Fatalf("legacy shape was accepted: %q => %#v, %v", text, config, problems)
		}
	}
}

func TestParseTokenatorFailsClosed(t *testing.T) {
	for _, text := range []string{"", "repos: [\n - name: example"} {
		config, problems := parseTokenatorConfig(text)
		if len(config.Repositories) != 0 || len(problems) == 0 {
			t.Fatalf("malformed input should freeze inventory: %#v, %v", config, problems)
		}
	}
}

func TestParseTokenatorReportsBadAndDuplicateEntries(t *testing.T) {
	config, problems := parseTokenatorConfig("org: snapcrafters\nrepos:\n  - name: example\n  - name: invalid/name\n  - name: example\n")
	if len(config.Repositories) != 1 || len(problems) != 2 {
		t.Fatalf("unexpected result: %#v, %v", config, problems)
	}
}
