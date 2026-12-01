package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/observation"
)

type gitFetchEOFClassifier struct{}

func (gitFetchEOFClassifier) ID() string { return "git-fetch-eof" }

func (gitFetchEOFClassifier) Family() string { return "external-service" }

func (gitFetchEOFClassifier) Classify(_ context.Context, input Input) (Match, error) {
	for index, line := range input.Lines {
		if diagnosticText(line) != "fatal: fetch-pack: invalid index-pack output" {
			continue
		}

		start := operationStart(input, index)
		cloning, earlyEOF := false, false

		for _, contextLine := range input.Lines[start:index] {
			text := diagnosticText(contextLine)
			if strings.HasPrefix(text, "cloning into '") && strings.HasSuffix(text, "'...") {
				cloning = true
			}

			if cloning && text == "fatal: early eof" {
				earlyEOF = true
			}
		}

		if !earlyEOF {
			continue
		}

		return Match{
			Matched:     true,
			Disposition: observation.Transient,
			Confidence:  0.95,
			Summary:     "Git clone received an incomplete pack before index-pack could finish; retry the external fetch without changing repository source.",
			Evidence:    input.Lines[start : index+1],
		}, nil
	}

	return Match{}, nil
}
