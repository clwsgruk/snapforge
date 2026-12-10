package triage

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/clwsgruk/snapforge/internal/observation"
)

const releaseForbidden = "curl: (22) The requested URL returned error: 403"

var failedShellExit = regexp.MustCompile(`^##\[error\]Process completed with exit code [1-9][0-9]*\.$`)

type githubReleaseLookupClassifier struct{}

func (githubReleaseLookupClassifier) ID() string { return "github-release-lookup-403" }

func (githubReleaseLookupClassifier) Family() string { return "external-service" }

func (githubReleaseLookupClassifier) Classify(_ context.Context, input Input) (Match, error) {
	if input.JobConclusion != "failure" || observation.CanonicalWorkflowPath(input.WorkflowPath) != observation.VersionSyncWorkflowPath {
		return Match{}, nil
	}

	if slices.ContainsFunc(input.Annotations, GitHubAccessDenied) || slices.ContainsFunc(input.Lines, GitHubAccessDenied) {
		return Match{}, nil
	}

	for index := 1; index+1 < len(input.Lines); index++ {
		if logText(input.Lines[index]) != releaseForbidden || !failedShellExit.MatchString(logText(input.Lines[index+1])) {
			continue
		}

		start := operationStart(input, index+1)
		if start >= index || logText(input.Lines[index-1]) != "##[endgroup]" {
			continue
		}

		evidence := releaseLookupEvidence(input.Lines[start : index-1])
		if len(evidence) == 0 {
			continue
		}

		return Match{
			Matched: true, Disposition: observation.Transient, Confidence: 0.9,
			Summary:  "GitHub returned HTTP 403 during the upstream release lookup.",
			Evidence: append(evidence, input.Lines[index], input.Lines[index+1]),
		}, nil
	}

	return Match{}, nil
}

// GitHubAccessDenied recognizes explicit authentication and access denials
// which must survive excerpt selection and disqualify an ordinary 403 retry.
func GitHubAccessDenied(line string) bool {
	line = strings.ToLower(line)
	for _, reason := range []string{"bad credentials", "requires authentication", "authentication failed", "resource not accessible", "permission denied", "insufficient permission", "insufficient scope", "not permitted", "requires additional permissions", "saml", "single sign-on", "sso authorization", "must authorize"} {
		if strings.Contains(line, reason) {
			return true
		}
	}

	return false
}

// The first line of an Actions Run group is a caption. The following lines
// are the actual script. Shell metadata and environment entries are not code.
func releaseLookupEvidence(group []string) []string {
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
				return releaseScriptEvidence(group[1:1+len(script)], strings.Join(script, "\n"), false)
			case "-e -o pipefail", "--noprofile --norc -e -o pipefail":
				return releaseScriptEvidence(group[1:1+len(script)], strings.Join(script, "\n"), true)
			default:
				return nil
			}
		}

		script = append(script, text)
	}

	return nil
}
