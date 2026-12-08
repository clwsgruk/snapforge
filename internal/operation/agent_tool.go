package operation

import (
	"net/url"
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

const maxToolSummaryBytes = 512

// ToolSummary projects the selected command, URL or path into public evidence.
// Unrecognized tools, malformed arguments and oversized details have no summary.
func ToolSummary(tool, value string) string {
	if value == "" || len(value) > 8192 {
		return ""
	}

	var summary string

	switch tool {
	case "bash", "shell":
		summary = shellSummary(value)
	case "webfetch":
		summary = fetchSummary(value)
	case "read", "glob", "grep":
		summary = fileToolSummary(tool, value)
	case "write", "edit":
		summary = fileSummary(value)
	}

	if len(summary) > maxToolSummaryBytes {
		return ""
	}

	return summary
}

// Filenames often prefix a token with an underscore, which hides its
// usual word boundary from a prose-oriented credential matcher.
func safeOperand(value string) bool {
	return IsDiagnostic(value) && !embeddedCredential.MatchString(value)
}

var embeddedCredential = regexp.MustCompile(`(?i)(?:gh[pousr]_|github_pat_|sk-)[a-z0-9_-]{16,}|(?:AKIA|ASIA)[A-Z0-9]{16}|eyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}`)

var publicPath = regexp.MustCompile(`^[A-Za-z0-9_./+@ -]+$`)

func fileSummary(value string) string {
	if !publicPath.MatchString(value) || strings.TrimSpace(value) != value || !safeOperand(value) {
		return ""
	}

	return value
}

// Some services put a credential in the URL path (for example, a webhook).
// Retain paths only on public code and documentation routes.
func fetchSummary(value string) string {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || !safeOperand(u.Host) {
		return ""
	}

	u.User, u.RawQuery, u.Fragment, u.RawFragment, u.ForceQuery = nil, "", "", "", false
	if !publicFetchPath(u) || fileSummary(u.Path) == "" || slices.Contains(strings.Split(u.Path, "/"), "..") {
		u.Path, u.RawPath = "", ""
	}

	return u.String()
}

func publicFetchPath(u *url.URL) bool {
	switch strings.ToLower(u.Hostname()) {
	case "github.com":
		parts := strings.SplitN(strings.TrimPrefix(u.Path, "/"), "/", 4)

		return len(parts) >= 3 && parts[0] != "" && parts[1] != "" && slices.Contains(githubResources, parts[2])
	case "raw.githubusercontent.com":
		return true
	case "snapcraft.io":
		return strings.HasPrefix(u.Path, "/docs/")
	case "documentation.ubuntu.com":
		return strings.HasPrefix(u.Path, "/snapcraft/")
	case "api.github.com":
		return strings.HasPrefix(u.Path, "/repos/")
	default:
		return false
	}
}

var githubResources = []string{"blob", "tree", "raw", "commit", "commits", "pull", "issues", "actions", "releases", "compare", "archive"}

const hiddenArgs = " [arguments withheld]"

func shellSummary(command string) string {
	file, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil || len(file.Stmts) == 0 {
		return ""
	}

	commands := make([]string, 0, len(file.Stmts))
	for _, stmt := range file.Stmts {
		commands = append(commands, statementSummary(stmt, 0))
	}

	return strings.Join(commands, "; ")
}

func statementSummary(stmt *syntax.Stmt, depth int) string {
	if depth > 12 || stmt.Background || stmt.Disown || stmt.Coprocess || stmt.Negated {
		return "[command withheld]"
	}

	switch c := stmt.Cmd.(type) {
	case *syntax.BinaryCmd:
		return statementSummary(c.X, depth+1) + " " + c.Op.String() + " " + statementSummary(c.Y, depth+1)
	case *syntax.CallExpr:
		if len(c.Args) > 0 {
			return callSummary(c, stmt)
		}
	}

	return "[command withheld]"
}

func callSummary(call *syntax.CallExpr, stmt *syntax.Stmt) string {
	program := literalWord(call.Args[0])
	args := call.Args[1:]

	switch program {
	case "git", "curl", "wget", "cat", "head", "tail", "ls", "pwd", "cd", "wc", "rg", "grep", "sed", "find", "patch", "diff", "python", "python3", "bash", "sh", "echo", "printf", "jq", "make", "snapcraft", "go", "tar", "cp", "mv", "mkdir", "test":
	default:
		return "[command withheld]"
	}

	if len(call.Assigns) != 0 || len(stmt.Redirs) != 0 {
		return program + hiddenArgs
	}

	if len(args) == 0 {
		return program
	}

	if program == "sed" && len(args) == 3 && literalWord(args[0]) == "-n" {
		rangeToPrint := literalWord(args[1])

		path := publicOperand("cat", args[2])
		if printRange.MatchString(rangeToPrint) && path != "" {
			return "sed -n '" + rangeToPrint + "' " + path
		}
	}

	if program == "git" {
		subcommand := literalWord(args[0])
		if !slices.Contains([]string{"status", "diff", "show", "log", "rev-parse", "ls-files", "branch", "describe", "apply", "clone", "checkout"}, subcommand) {
			return program + hiddenArgs
		}

		program += " " + subcommand
		args = args[1:]
	}

	var summary strings.Builder
	summary.WriteString(program)

	for _, arg := range args {
		value := publicOperand(program, arg)
		if value == "" {
			return program + hiddenArgs
		}

		summary.WriteByte(' ')
		summary.WriteString(value)
	}

	return summary.String()
}

func literalWord(word *syntax.Word) string {
	if len(word.Parts) == 1 {
		switch quoted := word.Parts[0].(type) {
		case *syntax.SglQuoted:
			if !quoted.Dollar {
				return quoted.Value
			}
		case *syntax.DblQuoted:
			if !quoted.Dollar {
				return (&syntax.Word{Parts: quoted.Parts}).Lit()
			}
		}
	}

	return word.Lit()
}

func publicOperand(program string, arg *syntax.Word) string {
	word := literalWord(arg)

	if word == "" {
		return ""
	}

	if program == "curl" || program == "wget" {
		if strings.HasPrefix(word, "-") && downloadFlag.MatchString(word) {
			return word
		}

		return fetchSummary(word)
	}

	if (program == "head" || program == "tail" || program == "git log") && countFlag.MatchString(word) {
		return word
	}

	if strings.HasPrefix(word, "-") {
		if slices.Contains(publicFlags, word) || program == "ls" && listingFlag.MatchString(word) {
			return word
		}

		return ""
	}

	switch program {
	case "cd", "ls", "cat", "head", "tail", "wc", "git diff", "git show", "git ls-files", "git rev-parse", "git status":
		if fileSummary(word) != "" {
			if strings.Contains(word, " ") {
				return "'" + word + "'"
			}

			return word
		}
	}

	return ""
}

var (
	countFlag    = regexp.MustCompile(`^-[0-9]{1,5}$`)
	listingFlag  = regexp.MustCompile(`^-[alhtrdF]{1,8}$`)
	printRange   = regexp.MustCompile(`^[0-9]+(,[0-9]+)?p$`)
	downloadFlag = regexp.MustCompile(`^-[fsSLI]+$`)
	publicFlags  = []string{
		"--", "-a", "-l", "-la", "-al", "-n", "-c", "-w", "-s", "-h", "--short", "--branch",
		"--porcelain", "--stat", "--check", "--name-only", "--oneline", "--no-pager", "--no-color", "--version", "--help",
	}
)
