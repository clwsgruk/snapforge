package collection

import (
	"reflect"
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
	config, problems := ParseTokenatorConfig(liveTokenatorConfig)
	if len(problems) != 0 {
		t.Fatalf("unexpected parse problems: %v", problems)
	}
	if config.Organisation != "snapcrafters" || len(config.Repositories) != 3 {
		t.Fatalf("unexpected config: %#v", config)
	}
	if got := config.Repositories[0].Tracks; !reflect.DeepEqual(got, []TokenatorTrack{DefaultTokenatorTrack}) {
		t.Fatalf("unexpected shorthand tracks: %#v", got)
	}
	if got := config.Repositories[1].Tracks[0].Branch; got != "2204" {
		t.Fatalf("numeric branch was not normalized: %q", got)
	}
}

func TestParseTokenatorSupportsSingleKeyEntries(t *testing.T) {
	config, problems := ParseTokenatorConfig(`
snaps:
  - name: android-studio
  - gimp:
      tracks:
        - name: preview
          branch: preview
`)
	if len(problems) != 0 || len(config.Repositories) != 2 || config.Repositories[1].Name != "gimp" {
		t.Fatalf("unexpected result: %#v, %v", config, problems)
	}
}

func TestParseTokenatorFailsClosed(t *testing.T) {
	for _, text := range []string{"", "repos: [\n - name: example"} {
		config, problems := ParseTokenatorConfig(text)
		if len(config.Repositories) != 0 || len(problems) == 0 {
			t.Fatalf("malformed input should freeze inventory: %#v, %v", config, problems)
		}
	}
}

func TestParseTokenatorReportsBadAndDuplicateEntries(t *testing.T) {
	config, problems := ParseTokenatorConfig("repos:\n  - name: example\n  - 12\n  - name: example\n")
	if len(config.Repositories) != 1 || len(problems) != 2 {
		t.Fatalf("unexpected result: %#v, %v", config, problems)
	}
}
