package triage

import (
	"fmt"
	"regexp"
	"strings"
)

// EvidenceVersion identifies excerpts with original line and operation provenance.
const EvidenceVersion = 1

// LineSource identifies a retained log line in the original job log. Missing
// positions and segment changes break contextual matching; annotations are separate.
type LineSource struct {
	Line    int `json:"line"`
	Segment int `json:"segment"`
}

// EvidenceReference links a match to its original log position or one-based
// annotation index. Unpositioned diagnostic lines carry only the log kind.
type EvidenceReference struct {
	Kind       string
	Line       int
	Segment    int
	Annotation int
}

func evidenceReferences(input Input, evidence []string) []EvidenceReference {
	result := []EvidenceReference{}
	valid := validSources(input.Lines, input.LineSources, input.EvidenceVersion)

	for _, line := range evidence {
		for index, candidate := range input.Lines {
			if candidate != line {
				continue
			}

			reference := EvidenceReference{Kind: "log"}

			if valid {
				source := input.LineSources[index]
				reference.Line = source.Line
				reference.Segment = source.Segment
			}

			result = append(result, reference)
		}

		for index, candidate := range input.Annotations {
			if candidate == line {
				result = append(result, EvidenceReference{
					Kind:       "annotation",
					Annotation: index + 1,
				})
			}
		}
	}

	return result
}

func validSources(lines []string, sources []LineSource, version int) bool {
	if version != EvidenceVersion || len(lines) != len(sources) {
		return false
	}

	previous := LineSource{}

	for _, source := range sources {
		if source.Line <= previous.Line || source.Segment < previous.Segment || source.Segment < 1 {
			return false
		}

		previous = source
	}

	return true
}

// operationStart limits context to contiguous lines from the same operation.
// The bound counts original log lines.
func operationStart(input Input, index int) int {
	if !validSources(input.Lines, input.LineSources, input.EvidenceVersion) {
		return index
	}

	start := index

	for start > 0 {
		current := input.LineSources[start]
		previous := input.LineSources[start-1]
		sameOperation := current.Segment == previous.Segment
		contiguous := current.Line == previous.Line+1
		withinLookback := input.LineSources[index].Line-previous.Line <= 50

		if !sameOperation || !contiguous || !withinLookback {
			break
		}

		if strings.Contains(strings.ToLower(input.Lines[start-1]), "conclusion=success") {
			break
		}

		start--
		if strings.Contains(strings.ToLower(input.Lines[start]), "##[group]") {
			break
		}
	}

	return start
}

var diagnosticTimestamp = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\S+\s+`)

func logText(line string) string {
	return diagnosticTimestamp.ReplaceAllString(strings.TrimSpace(line), "")
}

func diagnosticText(line string) string {
	return strings.ToLower(strings.TrimSpace(strings.TrimPrefix(logText(line), "##[error]")))
}

func agentEvidence(input Input) []string {
	result := []string{}

	valid := validSources(input.Lines, input.LineSources, input.EvidenceVersion)
	if !valid && len(input.Lines) > 0 {
		result = append(result, "Log excerpt has unknown continuity; adjacent text may come from unrelated operations.")
	}

	for index, line := range input.Lines {
		if valid {
			source := input.LineSources[index]
			if index > 0 {
				previous := input.LineSources[index-1]
				if source.Line != previous.Line+1 || source.Segment != previous.Segment {
					result = append(result, "[Omitted log range or operation boundary]")
				}
			}

			labeled := fmt.Sprintf("[log line %d, operation %d] %s", source.Line, source.Segment, line)
			result = append(result, labeled)
		} else {
			result = append(result, "[log] "+line)
		}
	}

	for _, annotation := range input.Annotations {
		result = append(result, "[GitHub annotation] "+annotation)
	}

	return result
}

func diagnosticLines(input Input) []string {
	lines := append([]string(nil), input.Lines...)

	return append(lines, input.Annotations...)
}

func matchingLines(lines []string, fragments ...string) []string {
	result := []string{}

	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}

		lower := strings.ToLower(line)

		for _, fragment := range fragments {
			if strings.Contains(lower, fragment) {
				result = appendUnique(result, line)

				break
			}
		}
	}

	return result
}
