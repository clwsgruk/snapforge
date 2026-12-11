package triage

import (
	"context"
	"slices"
	"strings"

	"github.com/clwsgruk/snapforge/internal/observation"
	"mvdan.cc/sh/v3/syntax"
)

const jqReleaseBodyError = `jq: error (at <stdin>:1): Cannot index string with string "body"`

// ReleaseSelectionGroupEnd locates the end of the echoed runner script when a
// version-selection pipeline exits 1 silently or jq reports a non-object release.
func ReleaseSelectionGroupEnd(lines []string, exit int) (int, bool) {
	if exit < 1 || exit >= len(lines) || !strings.Contains(lines[exit], "exit code 1.") || shellFailureCode(lines[exit]) != "1" {
		return 0, false
	}

	end := exit - 1
	if logText(lines[end]) == jqReleaseBodyError {
		end--
	}

	return end, end >= 0 && logText(lines[end]) == "##[endgroup]"
}

type releaseSelectionClassifier struct{}

func (releaseSelectionClassifier) ID() string     { return "github-release-selection" }
func (releaseSelectionClassifier) Family() string { return "external-service" }

func (releaseSelectionClassifier) Classify(_ context.Context, input Input) (Match, error) {
	if input.JobConclusion != "failure" || observation.CanonicalWorkflowPath(input.WorkflowPath) != observation.VersionSyncWorkflowPath ||
		slices.ContainsFunc(input.Annotations, GitHubAccessDenied) || slices.ContainsFunc(input.Lines, GitHubAccessDenied) {
		return Match{}, nil
	}

	exit := singleShellFailure(input.Lines)

	end, ok := ReleaseSelectionGroupEnd(input.Lines, exit)
	if !ok {
		return Match{}, nil
	}

	// A continued failure can be followed by a different failing step.
	if exit+1 >= len(input.Lines) || !strings.HasPrefix(logText(input.Lines[exit+1]),
		"##[end-action id=__snapcrafters_ci.__run;outcome=failure;conclusion=failure;") {
		return Match{}, nil
	}

	start := operationStart(input, exit+1)
	if start >= end || !strings.HasPrefix(logText(input.Lines[start]), "##[group]Run ") {
		return Match{}, nil
	}

	request := releaseSelectionRequest(input.Lines[start+1:end], exit-end == 2)
	if request == "" {
		return Match{}, nil
	}

	evidence := append([]string{request}, input.Lines[end+1:exit+1]...)
	if input.RunAttempt != 1 {
		return Match{
			Matched: true, HumanReview: true, Disposition: observation.Unknown, Evidence: evidence,
			Summary: "The release selection failed outside the first attempt. Review the response and tag filters.",
		}, nil
	}

	return Match{
		Matched: true, Disposition: observation.Transient, Confidence: StrongConfidence, Evidence: evidence,
		Summary: "The version sync could not select a version from the public GitHub release list. Retry the first failed attempt once.",
	}, nil
}

// Other failed steps in the same job may need a different recovery.
func singleShellFailure(lines []string) int {
	exit := -1

	for i, line := range lines {
		if !strings.Contains(line, "##[error]Process completed with exit code ") || shellFailureCode(line) == "" {
			continue
		}

		if exit >= 0 {
			return -1
		}

		exit = i
	}

	return exit
}

// Require both the release selector and its sole following command, the local
// recipe version update. Another silent command could have produced exit 1.
func releaseSelectionRequest(group []string, bodyError bool) string {
	if len(group) < 2 {
		return ""
	}

	switch logText(group[len(group)-1]) {
	case "shell: /usr/bin/bash --noprofile --norc -e -o pipefail {0}", "shell: bash --noprofile --norc -e -o pipefail {0}":
	default:
		return ""
	}

	lines := make([]string, len(group)-1)
	for i := range lines {
		lines[i] = runnerScriptTime.ReplaceAllString(group[i], "")
	}

	script := strings.Join(lines, "\n")

	file, err := syntax.NewParser().Parse(strings.NewReader(script), "")
	if err != nil || len(file.Stmts) != 2 {
		return ""
	}

	switch scriptText(script, file.Stmts[1]) {
	case `sed -i 's/^\(version: \).*$/\1'"$VERSION"'/' snap/snapcraft.yaml`, `sed -i 's/^\(version: \).*$/\1'"'$VERSION'"'/' snap/snapcraft.yaml`:
	default:
		return ""
	}

	call, ok := plainCommand(file.Stmts[0]).(*syntax.CallExpr)
	if !ok || len(call.Args) != 0 || len(call.Assigns) != 1 {
		return ""
	}

	assign := call.Assigns[0]
	if assign.Name == nil || assign.Name.Value != "VERSION" || assign.Value == nil || assign.Index != nil || assign.Append {
		return ""
	}

	sub := soleSubstitution(assign.Value.Parts)
	if sub == nil || len(sub.Stmts) != 1 {
		return ""
	}

	curl := releaseSelectionCurl(sub.Stmts[0], script, bodyError)
	if curl == nil {
		return ""
	}

	return group[curl.Pos().Line()-1]
}

// Match the two local release-list selectors. A different jq expression or
// grep predicate can fail for an unrelated reason on a valid releases array.
func releaseSelectionCurl(stmt *syntax.Stmt, script string, bodyError bool) *syntax.CallExpr {
	filters := []string{"jq .", "grep tag_name", `grep -vE "beta|rc"`, "head -n 1", `cut -d'"' -f4`, "tr -d 'v'"}
	if bodyError {
		filters = []string{
			`jq '.[] | select(.body | test("lts")) | select(.tag_name | test("rc") | not) | {name, tag_name, published_at}'`,
			`jq -s 'sort_by(.tag_name) | reverse | .[0]'`, "grep -w name", `awk '{print $2}'`, `tr -d '"'`, `cut -d "," -f1`,
		}
	}

	for _, filter := range slices.Backward(filters) {
		pipe, ok := plainCommand(stmt).(*syntax.BinaryCmd)
		if !ok || pipe.Op != syntax.Pipe || scriptText(script, pipe.Y) != filter {
			return nil
		}

		stmt = pipe.X
	}

	curl, ok := plainCommand(stmt).(*syntax.CallExpr)
	if !ok || len(curl.Assigns) != 0 || len(curl.Args) != 3 || curl.Args[0].Lit() != "curl" {
		return nil
	}

	flag := curl.Args[1].Lit()

	url := scriptText(script, curl.Args[2])
	if (flag != "-s" && flag != "-sL") || !literalReleaseEndpoint(url) || !strings.HasSuffix(strings.Trim(url, `"'`), "/releases") {
		return nil
	}

	return curl
}
