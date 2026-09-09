package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
)

type snapcraftServiceClassifier struct{}

// RecoverySnapcraftBadRequest permits repeated retries for Snapcraft's opaque
// service-side BadRequest response without spending the ordinary rerun budget.
const RecoverySnapcraftBadRequest = "snapcraft-bad-request"

func (snapcraftServiceClassifier) ID() string { return "snapcraft-service" }

func (snapcraftServiceClassifier) Classify(_ context.Context, input Input) (Signal, error) {
	internalLines := matchingLines(input.Lines, "snapcraft internal error")
	joined := strings.ToLower(strings.Join(internalLines, "\n"))
	if !strings.Contains(joined, "snapcraft internal error") {
		return Signal{}, nil
	}
	for _, signature := range []string{"snapcraft internal error: servererror()", "snapcraft internal error: badrequest()", "ssleoferror", "contentdecodingerror", "chunkedencodingerror", "incompleteread", "connectionreseterror", "remotedisconnected"} {
		if strings.Contains(joined, signature) {
			recovery := ""
			if signature == "snapcraft internal error: badrequest()" {
				recovery = RecoverySnapcraftBadRequest
			}
			return Signal{
				ClassifierID: "snapcraft-service", Matched: true, Disposition: harness.Transient, Confidence: 0.95,
				Summary:  "Snapcraft failed while communicating with a remote service before producing trustworthy repository evidence.",
				Evidence: matchingLines(input.Lines, "snapcraft internal error", signature), Authoritative: true, Recovery: recovery,
			}, nil
		}
	}
	return Signal{
		ClassifierID: "snapcraft-service", Matched: true, Disposition: harness.Unknown, Confidence: 0.55,
		Summary:  "Snapcraft reported an internal error that is not a recognized service-side transient.",
		Evidence: matchingLines(input.Lines, "snapcraft internal error"),
	}, nil
}
