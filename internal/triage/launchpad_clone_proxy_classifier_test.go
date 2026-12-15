package triage

import (
	"slices"
	"strings"
	"testing"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/observation"
)

func cloneProxyLines(destination, repository string) []string {
	return []string{
		"Cloning into '" + destination + "'...",
		`[08/Dec/2026:02:17:39 +0000] "CONNECT git.launchpad.net:443 HTTP/1.1" 501 26 "-" "git/2.43.0"`,
		"fatal: unable to access 'https://git.launchpad.net/~bot/team-craft-remote-build/+git/" + repository + "/': CONNECT tunnel failed, response 501",
	}
}

func TestLaunchpadCloneProxyBindsRepository(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		name := hegel.Draw(ht, hegel.FromRegex(`[a-z][a-z0-9-]{0,39}`, true))
		repository := "snapcraft-" + name

		destination := repository
		if hegel.Draw(ht, hegel.Booleans()) {
			destination += "-other"
		}

		lines := cloneProxyLines(destination, repository)
		if hegel.Draw(ht, hegel.Booleans()) {
			lines[2] = strings.Replace(lines[2], "/':", "':", 1)
		}

		input := Input{EvidenceVersion: EvidenceVersion, Lines: lines, LineSources: contiguousSources(lines)}

		match, err := (launchpadCloneProxyClassifier{}).Classify(t.Context(), input)
		if err != nil || match.Matched != (destination == repository) {
			ht.Fatalf("destination %q, repository %q: match=%+v err=%v", destination, repository, match, err)
		}

		if match.Matched && (match.Disposition != observation.Transient || match.Recovery != RecoveryOrdinary || !slices.Equal(match.Evidence, lines)) {
			ht.Fatalf("unexpected clone diagnosis: %+v", match)
		}
	}, hegel.WithTestCases(1000))
}

func TestLaunchpadCloneProxyRequiresOriginalNeighbors(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		lines := cloneProxyLines("snapcraft-example", "snapcraft-example")
		first := hegel.Draw(ht, hegel.Integers(1, 100_000))
		segment := hegel.Draw(ht, hegel.Integers(1, 100_000))
		sources := make([]LineSource, len(lines))

		sources[0] = LineSource{Line: first, Segment: segment}
		for i := 1; i < len(sources); i++ {
			sources[i] = LineSource{
				Line:    sources[i-1].Line + hegel.Draw(ht, hegel.Integers(1, 3)),
				Segment: sources[i-1].Segment + hegel.Draw(ht, hegel.Integers(0, 1)),
			}
		}

		version := hegel.Draw(ht, hegel.SampledFrom([]int{0, EvidenceVersion, EvidenceVersion + 1}))
		input := Input{EvidenceVersion: version, Lines: lines, LineSources: sources}
		match, err := (launchpadCloneProxyClassifier{}).Classify(t.Context(), input)

		want := version == EvidenceVersion && sources[2].Line == first+2 && sources[2].Segment == segment
		if err != nil || match.Matched != want {
			ht.Fatalf("version %d, sources %v: match=%+v err=%v", version, sources, match, err)
		}
	})
}

func TestLaunchpadCloneProxyNearMisses(t *testing.T) {
	for _, tc := range []struct {
		name        string
		line        int
		before, now string
	}{
		{"quoted clone", 0, "Cloning", "echo Cloning"},
		{"other proxy host", 1, "net:443", "net.example:443"},
		{"other proxy port", 1, ":443", ":80"},
		{"other method", 1, "CONNECT", "GET"},
		{"proxy accepted tunnel", 1, "501", "200"},
		{"proxy status prefix", 1, "501", "5010"},
		{"prose about a proxy response", 1, `26 "-" "git/2.43.0"`, "would be an unsupported operation"},
		{"other clone host", 2, "net/", "net.example/"},
		{"ordinary repository", 2, "-craft-remote-build", ""},
		{"other Git error", 2, "response 501", "response 403"},
		{"quoted Git error", 2, "fatal:", "expected fatal:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := cloneProxyLines("snapcraft-example", "snapcraft-example")
			original := lines[tc.line]
			lines[tc.line] = strings.Replace(original, tc.before, tc.now, 1)
			input := Input{EvidenceVersion: EvidenceVersion, Lines: lines, LineSources: contiguousSources(lines), Annotations: []string{original}}

			match, err := (launchpadCloneProxyClassifier{}).Classify(t.Context(), input)
			if err != nil || match.Matched {
				t.Fatalf("matched near miss: %+v, err=%v", match, err)
			}
		})
	}
}

func TestLaunchpadCloneProxyWithConflictingDiagnosis(t *testing.T) {
	lines := cloneProxyLines("snapcraft-example", "snapcraft-example")
	lines = append(lines, "Cannot use --build-on, architecture list is already set in snapcraft.yaml")
	input := Input{Finding: observation.Finding{Repository: "example/repo"}, Lines: lines, LineSources: contiguousSources(lines), EvidenceVersion: EvidenceVersion}

	decision, matches, err := New(Registry(), nil).classifyRules(t.Context(), input)
	if err != nil || !decision.ReviewRequired || decision.Authoritative ||
		!slices.Equal(matchIDs(matches), []string{"launchpad-git-clone-proxy-501", "snapcraft-architecture-conflict"}) {
		t.Fatalf("decision=%+v matches=%v err=%v", decision, matchIDs(matches), err)
	}
}
