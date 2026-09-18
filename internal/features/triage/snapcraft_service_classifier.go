package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
)

type snapcraftServiceClassifier struct{}

func (snapcraftServiceClassifier) ID() string { return "snapcraft-service" }

func (snapcraftServiceClassifier) Family() string { return "snapcraft-remote-build" }

func (r snapcraftServiceClassifier) Classify(_ context.Context, input Input) (Match, error) {
	evidence := []string{}

	for _, line := range diagnosticLines(input) {
		lower := diagnosticText(line)
		if !strings.HasPrefix(lower, "snapcraft internal error:") || snapcraftErrorKind(lower) != "ordinary" {
			continue
		}

		evidence = appendUnique(evidence, line)
	}

	if len(evidence) == 0 {
		return Match{}, nil
	}

	return Match{
		ClassifierID: r.ID(),
		Matched:      true,
		Disposition:  harness.Transient,
		Confidence:   0.95,
		Summary:      "Snapcraft reported a remote service failure.",
		Evidence:     evidence,
		Recovery:     RecoveryOrdinary,
	}, nil
}

func snapcraftErrorKind(line string) string {
	if line == "snapcraft internal error: badrequest()" {
		return "badrequest"
	}

	if line == "snapcraft internal error: servererror()" {
		return "ordinary"
	}

	for _, signature := range []string{
		"ssleoferror(",
		"contentdecodingerror(",
		"chunkedencodingerror(",
		"incompleteread(",
		"connectionreseterror(",
		"remotedisconnected(",
	} {
		if strings.HasPrefix(line, "snapcraft internal error: "+signature) {
			return "ordinary"
		}
	}

	return "unknown"
}
