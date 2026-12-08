package triage

import (
	"context"
	"regexp"

	"github.com/clwsgruk/snapforge/internal/observation"
)

var (
	launchpadProxyConnect501 = regexp.MustCompile(`^\[[^\]\r\n]+\] "CONNECT git\.launchpad\.net:443 HTTP/1\.[01]" 501 (?:[0-9]+|-)(?: "[^"\r\n]*" "[^"\r\n]*")?$`)
	launchpadCloneFailure501 = regexp.MustCompile(`^fatal: unable to access 'https://git\.launchpad\.net/~[a-z0-9][a-z0-9.+-]*/` +
		`[a-z0-9][a-z0-9.+-]*-craft-remote-build/\+git/(snapcraft-[a-z0-9][a-z0-9-]*)/?': CONNECT tunnel failed, response 501$`)
)

type launchpadCloneProxyClassifier struct{}

func (launchpadCloneProxyClassifier) ID() string { return "launchpad-git-clone-proxy-501" }

func (launchpadCloneProxyClassifier) Family() string { return "external-service" }

func (launchpadCloneProxyClassifier) Classify(_ context.Context, input Input) (Match, error) {
	for i := 2; i < len(input.Lines); i++ {
		failure := launchpadCloneFailure501.FindStringSubmatch(logText(input.Lines[i]))
		if failure == nil || logText(input.Lines[i-2]) != "Cloning into '"+failure[1]+"'..." {
			continue
		}

		if !launchpadProxyConnect501.MatchString(logText(input.Lines[i-1])) || operationStart(input, i) > i-2 {
			continue
		}

		return Match{
			Matched:     true,
			Disposition: observation.Transient,
			Confidence:  0.95,
			Summary:     "The Launchpad build proxy returned HTTP 501 while Git was cloning the generated Snapcraft repository.",
			Evidence:    input.Lines[i-2 : i+1],
		}, nil
	}

	return Match{}, nil
}
