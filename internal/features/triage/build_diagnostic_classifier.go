package triage

import (
	"context"
	"regexp"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
)

var compilerDiagnostic = regexp.MustCompile(`(?i)\S+\.(c|cpp|h|hpp):[0-9]+:[0-9]+: (fatal )?error:`)

type buildDiagnosticClassifier struct{}

func (buildDiagnosticClassifier) ID() string { return "build-diagnostic" }

func (buildDiagnosticClassifier) Classify(_ context.Context, input Input) (Signal, error) {
	for _, line := range input.Lines {
		if !compilerDiagnostic.MatchString(line) && !strings.Contains(strings.ToLower(line), "rustup could not choose a version of rustc") {
			continue
		}
		return Signal{
			ClassifierID: "build-diagnostic", Matched: true, Disposition: harness.Unknown, Confidence: 0.6,
			Summary: "A compiler or toolchain diagnostic needs root-cause analysis; missing output is not proof of a transient failure.", Evidence: []string{line}, ReviewRequired: true,
		}, nil
	}
	return Signal{}, nil
}
