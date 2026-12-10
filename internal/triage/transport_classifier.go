package triage

import (
	"context"
	"regexp"
	"strings"

	"github.com/clwsgruk/snapforge/internal/observation"
)

var serverResponse = regexp.MustCompile(`(?i)(requested url returned error:|http error)\s*(500|502|503|504)\b`)

// This public release mirror is used by version-sync jobs. A generic curl
// timeout could instead be a local service that never started.
var gnuMirrorConnectTimeout = regexp.MustCompile(`^curl: \(28\) failed to connect to ftp\.gnu\.org port 443 after [1-9][0-9]* ms: could not connect to server$`)

type transportClassifier struct{}

func (transportClassifier) ID() string { return "external-transport" }

func (transportClassifier) Family() string { return "external-service" }

func (transportClassifier) Classify(_ context.Context, input Input) (Match, error) {
	evidence := boundReleaseFailure(input, releaseStreamPrefix)

	for index, line := range input.Lines {
		if gnuMirrorConnectTimeout.MatchString(diagnosticText(line)) {
			evidence = appendUnique(evidence, line)

			continue
		}

		lower := strings.ToLower(line)
		start := operationStart(input, index)
		context := strings.ToLower(strings.Join(input.Lines[start:index+1], "\n"))
		gitFailure := strings.Contains(lower, "fatal: unable to access 'http")
		curlFailure := strings.Contains(lower, "curl: (22)") && strings.Contains(context, "https://") && strings.Contains(context, "curl ")
		httpFailure := serverResponse.MatchString(line) && (gitFailure || curlFailure)
		tlsTermination := gitFailure && strings.Contains(lower, "gnutls recv error (-110): the tls connection was non-properly terminated.")
		proxyFailure := strings.Contains(lower, "proxy connect aborted") && gitFailure
		snapEOF := strings.Contains(lower, "download snap ") && strings.Contains(lower, "(unexpected eof)")

		proxyRead := strings.Contains(lower, "error reading from remote server") && strings.Contains(context, "502 proxy error")
		if !httpFailure && !tlsTermination && !proxyFailure && !snapEOF && !proxyRead {
			continue
		}

		evidence = appendUnique(evidence, input.Lines[start:index+1]...)
	}

	if len(evidence) == 0 {
		return Match{}, nil
	}

	return Match{
		Matched:     true,
		Disposition: observation.Transient,
		Confidence:  .95,
		Summary:     "The failing external fetch reported a server/transport failure; retry without changing repository source.",
		Evidence:    evidence,
	}, nil
}
