package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
)

type snapcraftServiceClassifier struct{}

func (snapcraftServiceClassifier) ID() string { return "snapcraft-service" }

func (snapcraftServiceClassifier) Classify(_ context.Context, input Input) (Signal, error) {
	joined := strings.ToLower(strings.Join(input.Lines, "\n"))
	if !strings.Contains(joined, "snapcraft internal error") {
		return Signal{}, nil
	}
	for _, signature := range []string{"snapcraft internal error: servererror()", "ssleoferror", "contentdecodingerror", "chunkedencodingerror", "incompleteread", "connectionreseterror", "remotedisconnected"} {
		if strings.Contains(joined, signature) {
			return Signal{
				ClassifierID: "snapcraft-service", Matched: true, Disposition: harness.Transient, Confidence: 0.95,
				Summary:  "Snapcraft failed while communicating with a remote service before producing trustworthy repository evidence.",
				Evidence: matchingLines(input.Lines, "snapcraft internal error", signature), Authoritative: true,
			}, nil
		}
	}
	return Signal{
		ClassifierID: "snapcraft-service", Matched: true, Disposition: harness.Unknown, Confidence: 0.55,
		Summary:  "Snapcraft reported an internal error that is not a recognized service-side transient.",
		Evidence: matchingLines(input.Lines, "snapcraft internal error"),
	}, nil
}
