package operation

import (
	"encoding/json"
	"regexp"
	"strings"
)

// FileToolArgs contains only the file and search arguments shown to reviewers.
// Unrecognized input fields (including bodies of edits and writes) are discarded.
type FileToolArgs struct {
	Path    string `json:"path,omitempty"`
	Pattern string `json:"pattern,omitempty"`
	Include string `json:"include,omitempty"`
	Offset  int    `json:"offset,omitempty"`
	Limit   int    `json:"limit,omitempty"`
}

var searchPattern = regexp.MustCompile(`^[A-Za-z0-9_,./*?{}\[\]+@^$|(): -]{1,180}$`)

// Summary emits a canonical JSON detail when there is more than a path to show.
func (a FileToolArgs) Summary(tool string) string {
	var result FileToolArgs

	result.Path = fileSummary(a.Path)

	switch tool {
	case "read":
		if result.Path == "" || a.Offset < 0 || a.Limit < 0 || a.Offset > 1<<31-1 || a.Limit > 1<<31-1 || a.Offset == 0 && a.Limit == 0 {
			return ""
		}

		result.Offset, result.Limit = a.Offset, a.Limit
	case "glob", "grep":
		if !searchPattern.MatchString(a.Pattern) || !safeOperand(a.Pattern) {
			return ""
		}

		result.Pattern = a.Pattern
		if tool == "grep" && searchPattern.MatchString(a.Include) && safeOperand(a.Include) {
			result.Include = a.Include
		}
	default:
		return ""
	}

	data, err := json.Marshal(result)
	if err != nil || len(data) > maxToolSummaryBytes {
		return ""
	}

	return string(data)
}

func fileToolSummary(tool, value string) string {
	if !strings.HasPrefix(value, "{") {
		return fileSummary(value)
	}

	var args FileToolArgs
	if json.Unmarshal([]byte(value), &args) != nil {
		return ""
	}

	return args.Summary(tool)
}
