package triage

import (
	"context"
	"regexp"
	"strings"

	"github.com/clwsgruk/snapforge/internal/observation"
)

// Snapcraft prints the archive proxy access log before the failed package URL.
var archivePackageRequest = regexp.MustCompile(`^\[[^\]\r\n]+\] "GET (http://ftpmaster\.internal/ubuntu/pool/[^\s"?#]+\.deb) HTTP/1\.[01]" (200|407) [0-9]+ "-" "Debian APT-HTTP/[^"]+"$`)

type launchpadArchiveClassifier struct{}

func (launchpadArchiveClassifier) ID() string { return "launchpad-archive-unavailable" }

func (launchpadArchiveClassifier) Family() string { return "external-service" }

func (launchpadArchiveClassifier) Classify(_ context.Context, input Input) (Match, error) {
	evidence := []string{}

	for _, line := range diagnosticLines(input) {
		lower := strings.ToLower(line)
		archiveFetch := strings.Contains(lower, "e: failed to fetch http://ftpmaster.internal/ubuntu/")

		connectionFailure := strings.Contains(lower, "could not connect to ftpmaster.internal:") ||
			strings.Contains(lower, "unable to connect to ftpmaster.internal:")
		if archiveFetch && connectionFailure {
			evidence = appendUnique(evidence, line)
		}
	}

	for index, line := range input.Lines {
		url, found := strings.CutPrefix(archiveLogText(line), "Failed to fetch package from ")
		if found {
			evidence = appendUnique(evidence, archiveProxyFailure(input, index, strings.TrimSuffix(url, "."))...)
		}
	}

	if len(evidence) == 0 {
		return Match{}, nil
	}

	return Match{
		Matched:     true,
		Disposition: observation.Transient,
		Confidence:  1,
		Summary:     "The remote build could not fetch a package from the Launchpad Ubuntu archive.",
		Evidence:    evidence,
	}, nil
}

// Require a successful package download from the same archive shortly before
// the proxy rejects this exact package, all in one continuous operation.
func archiveProxyFailure(input Input, index int, url string) []string {
	start := operationStart(input, index)
	if index-start < 2 {
		return nil
	}

	denial := archivePackageRequest.FindStringSubmatch(archiveLogText(input.Lines[index-1]))
	if denial == nil || denial[1] != url || denial[2] != "407" {
		return nil
	}

	for i := index - 2; i >= start; i-- {
		request := archivePackageRequest.FindStringSubmatch(archiveLogText(input.Lines[i]))
		if request != nil && request[2] == "200" {
			return []string{input.Lines[i], input.Lines[index-1], input.Lines[index]}
		}
	}

	return nil
}

func archiveLogText(line string) string {
	return diagnosticTimestamp.ReplaceAllString(strings.TrimSpace(line), "")
}
