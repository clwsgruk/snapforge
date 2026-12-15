package triage

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

const (
	releaseForbidden      = "curl: (22) The requested URL returned error: 403"
	releaseGatewayTimeout = "curl: (22) The requested URL returned error: 504"
	releaseStreamPrefix   = "curl: (92) HTTP/2 stream "
)

var (
	cancelledReleaseStream = regexp.MustCompile(`^curl: \(92\) HTTP/2 stream [1-9][0-9]* was not closed cleanly: CANCEL \(err 8\)$`)
	truncatedJQString      = regexp.MustCompile(`^jq: parse error: Unfinished string at EOF at line [0-9]+, column [0-9]+$`)
	runnerScriptTime       = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?Z( |$)`)
)

// ReleaseLookupExit returns the failed shell exit after a recognized curl
// diagnostic, allowing jq's truncated-input message after a cancelled stream.
func ReleaseLookupExit(lines []string, index int) (int, bool) {
	if index < 0 || index >= len(lines)-1 || !strings.Contains(lines[index], "curl: (") {
		return 0, false
	}

	exit := index + 1

	message := logText(lines[index])
	switch {
	case message == releaseForbidden, message == releaseGatewayTimeout:
	case cancelledReleaseStream.MatchString(message):
		if truncatedJQString.MatchString(logText(lines[exit])) {
			exit++
		}
	default:
		return 0, false
	}

	return exit, exit < len(lines) && shellFailureCode(lines[exit]) != ""
}

func shellFailureCode(line string) string {
	msg, ok := strings.CutPrefix(logText(line), "##[error]Process completed with exit code ")

	code, period := strings.CutSuffix(msg, ".")
	if !ok || !period || code == "" || code[0] < '1' || code[0] > '9' {
		return ""
	}

	if _, err := strconv.ParseUint(code, 10, 8); err != nil {
		return ""
	}

	return code
}

type githubReleaseLookupClassifier struct{}

func (githubReleaseLookupClassifier) ID() string { return "github-release-lookup-403" }

func (githubReleaseLookupClassifier) Family() string { return "external-service" }

func (githubReleaseLookupClassifier) Classify(_ context.Context, input Input) (Match, error) {
	evidence := boundReleaseFailure(input, releaseForbidden)
	if len(evidence) == 0 {
		return Match{}, nil
	}

	return Match{
		Matched: true, Disposition: observation.Transient, Confidence: 0.9,
		Summary:  "GitHub returned HTTP 403 during the upstream release lookup.",
		Evidence: evidence,
	}, nil
}

func eligibleReleaseLookup(input Input) bool {
	return input.JobConclusion == "failure" && observation.CanonicalWorkflowPath(input.WorkflowPath) == observation.VersionSyncWorkflowPath &&
		!slices.ContainsFunc(input.Annotations, GitHubAccessDenied) && !slices.ContainsFunc(input.Lines, GitHubAccessDenied)
}

func boundReleaseFailure(input Input, diagnostic string) []string {
	if !eligibleReleaseLookup(input) {
		return nil
	}

	for index := 1; index+1 < len(input.Lines); index++ {
		if !strings.Contains(input.Lines[index], diagnostic) || logText(input.Lines[index-1]) != "##[endgroup]" {
			continue
		}

		exit, ok := ReleaseLookupExit(input.Lines, index)
		if !ok || !strings.HasPrefix(logText(input.Lines[index]), diagnostic) {
			continue
		}

		start := operationStart(input, exit)
		if start >= index {
			continue
		}

		evidence := releaseLookupEvidence(input.Lines[start:index-1], shellFailureCode(input.Lines[exit]))
		if len(evidence) == 0 {
			continue
		}
		// The published assessment has a four-line evidence budget. Retain
		// the diagnostic and failed exit even for a long multiline command.
		if len(evidence)+exit-index+1 > operation.MaxClassificationEvidence {
			return slices.Concat([]string{input.Lines[index], input.Lines[exit]}, evidence, input.Lines[index+1:exit])
		}

		return append(evidence, input.Lines[index:exit+1]...)
	}

	return nil
}

// GitHubAccessDenied recognizes explicit authentication and access denials
// which must survive excerpt selection and disqualify an ordinary 403 retry.
func GitHubAccessDenied(line string) bool {
	line = strings.ToLower(line)
	for _, reason := range []string{"bad credentials", "requires authentication", "authentication failed", "input required and not supplied: token", "could not read username for 'https://github.com'", "resource not accessible", "permission denied", "insufficient permission", "insufficient scope", "not permitted", "requires additional permissions", "saml", "single sign-on", "sso authorization", "must authorize"} {
		if strings.Contains(line, reason) {
			return true
		}
	}

	return false
}

// The first line of an Actions Run group is a caption. The following lines
// are the actual script. Shell metadata and environment entries are not code.
func releaseLookupEvidence(group []string, exitCode string) []string {
	if len(group) < 3 || !strings.HasPrefix(logText(group[0]), "##[group]Run ") {
		return nil
	}

	script := make([]string, 0, len(group))
	for _, line := range group[1:] {
		text := logText(line)
		if label, ok := strings.CutPrefix(text, "shell: "); ok {
			shell := strings.Fields(label)
			if len(shell) < 3 || (shell[0] != "bash" && shell[0] != "/bin/bash" && shell[0] != "/usr/bin/bash") || shell[len(shell)-1] != "{0}" {
				return nil
			}

			options := strings.Join(shell[1:len(shell)-1], " ")
			switch options {
			case "-e", "--noprofile --norc -e":
				return releaseScriptEvidence(group[1:1+len(script)], strings.Join(script, "\n"), false, exitCode)
			case "-e -o pipefail", "--noprofile --norc -e -o pipefail":
				return releaseScriptEvidence(group[1:1+len(script)], strings.Join(script, "\n"), true, exitCode)
			default:
				return nil
			}
		}

		// A blank script line is reduced to its timestamp by redaction.
		// Keep the blank line and the original indentation of other lines.
		script = append(script, runnerScriptTime.ReplaceAllString(line, ""))
	}

	return nil
}
