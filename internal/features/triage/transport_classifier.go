package triage

import (
	"context"
	"regexp"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
)

var serverResponse = regexp.MustCompile(`(?i)(requested url returned error:|http error)\s*(500|502|503|504)\b`)

type transportClassifier struct{}

func (transportClassifier) ID() string { return "external-transport" }

func (transportClassifier) Classify(_ context.Context, input Input) (Signal, error) {
	for index, line := range input.Lines {
		lower := strings.ToLower(line)
		start := index
		for start > max(0, index-50) {
			previous := strings.ToLower(input.Lines[start-1])
			if strings.Contains(previous, "conclusion=success") {
				break
			}
			start--
			if strings.Contains(previous, "##[group]") {
				break
			}
		}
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
		return Signal{
			ClassifierID: "external-transport", Matched: true, Disposition: harness.Transient, Confidence: 0.95,
			Summary:  "The failing external fetch reported a server/transport failure; retry without changing repository source.",
			Evidence: append([]string(nil), input.Lines[start:index+1]...), Authoritative: true,
		}, nil
	}
	return Signal{}, nil
}
