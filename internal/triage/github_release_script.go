package triage

import (
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

var (
	releaseEndpoint = regexp.MustCompile(`^https://api\.github\.com/repos/[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+/releases/latest$`)
	shellVariable   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// Accept a direct curl lookup, optionally assigned through command
// substitution and piped through jq. A simple assignment immediately before
// the lookup may supply its URL. Unknown commands can make their own requests.
func releaseScriptEvidence(lines []string, script string, pipefail bool) []string {
	file, err := syntax.NewParser().Parse(strings.NewReader(script), "")
	if err != nil || len(file.Stmts) == 0 || strings.Contains(script, "curl: (22)") {
		return nil
	}

	first := file.Stmts[0]

	variable := releaseURLAssignment(script[first.Pos().Offset():first.End().Offset()])
	if variable != "" {
		if len(file.Stmts) < 2 {
			return nil
		}

		first = file.Stmts[1]
	}

	curl := lookupStatement(first, pipefail)
	if curl == nil || !readOnlyReleaseCurl(curl, script, variable) || !onlyLocalCommands(file, curl) {
		return nil
	}

	evidence := []string{}
	if variable != "" {
		evidence = append(evidence, lines[file.Stmts[0].Pos().Line()-1])
	}

	return append(evidence, lines[curl.Pos().Line()-1:curl.End().Line()]...)
}

// Only a foreground, unhandled lookup can explain the terminating status.
// With errexit, failure propagates through a scalar assignment. A pipeline
// additionally requires pipefail so jq cannot mask a failed download.
func lookupStatement(stmt *syntax.Stmt, pipefail bool) *syntax.CallExpr {
	call, ok := plainCommand(stmt).(*syntax.CallExpr)
	if ok && len(call.Args) == 0 && len(call.Assigns) == 1 {
		assignment := call.Assigns[0]
		if assignment.Name == nil || assignment.Append || assignment.Index != nil || assignment.Value == nil {
			return nil
		}

		sub := soleSubstitution(assignment.Value.Parts)
		if sub == nil || len(sub.Stmts) != 1 {
			return nil
		}

		stmt = sub.Stmts[0]
	}

	if pipe, ok := plainCommand(stmt).(*syntax.BinaryCmd); ok && pipefail && pipe.Op == syntax.Pipe {
		right, ok := plainCommand(pipe.Y).(*syntax.CallExpr)
		if !ok || len(right.Assigns) != 0 || len(right.Args) == 0 || right.Args[0].Lit() != "jq" {
			return nil
		}

		stmt = pipe.X
	}

	curl, _ := plainCommand(stmt).(*syntax.CallExpr)
	if curl == nil || len(curl.Assigns) != 0 || len(curl.Args) == 0 || curl.Args[0].Lit() != "curl" {
		return nil
	}

	return curl
}

func plainCommand(stmt *syntax.Stmt) syntax.Command {
	if stmt.Negated || stmt.Background || stmt.Coprocess || stmt.Disown || len(stmt.Redirs) != 0 {
		return nil
	}

	return stmt.Cmd
}

func soleSubstitution(parts []syntax.WordPart) *syntax.CmdSubst {
	if len(parts) != 1 {
		return nil
	}

	if quoted, ok := parts[0].(*syntax.DblQuoted); ok && !quoted.Dollar {
		parts = quoted.Parts
	}

	if len(parts) != 1 {
		return nil
	}

	sub, _ := parts[0].(*syntax.CmdSubst)

	return sub
}

func onlyLocalCommands(file *syntax.File, curl *syntax.CallExpr) bool {
	valid := true

	syntax.Walk(file, func(node syntax.Node) bool {
		switch cmd := node.(type) {
		case *syntax.FuncDecl, *syntax.DeclClause:
			valid = false
		case *syntax.CallExpr:
			if len(cmd.Args) > 0 && cmd != curl {
				switch cmd.Args[0].Lit() {
				case "jq", "sed", "echo", "printf", "test", "[", "exit", ":":
					// Common local operations in a snap version update.
				default:
					valid = false
				}
			}
		}

		return valid
	})

	return valid
}

func releaseURLAssignment(statement string) string {
	name, raw, ok := strings.Cut(statement, "=")
	if ok && shellVariable.MatchString(name) && literalReleaseEndpoint(raw) {
		return name
	}

	return ""
}

func literalReleaseEndpoint(word string) bool {
	if len(word) >= 2 && (word[0] == '"' || word[0] == '\'') && word[len(word)-1] == word[0] {
		word = word[1 : len(word)-1]
	}

	return releaseEndpoint.MatchString(word) && !strings.Contains(word, "/../") && !strings.Contains(word, "/./")
}

func releaseOperand(word, variable string) bool {
	if literalReleaseEndpoint(word) {
		return true
	}

	if len(word) >= 2 && word[0] == '"' && word[len(word)-1] == '"' {
		word = word[1 : len(word)-1]
	}

	return variable != "" && (word == "$"+variable || word == "${"+variable+"}")
}

// An allowlist is important here: curl options can add requests or introduce
// data, credentials, configuration files and alternative URLs.
func readOnlyReleaseCurl(call *syntax.CallExpr, script, variable string) bool {
	fail, endpoint, expectGET := false, false, false

	for _, arg := range call.Args[1:] {
		word := script[arg.Pos().Offset():arg.End().Offset()]
		switch {
		case expectGET:
			if word != "GET" {
				return false
			}

			expectGET = false
		case word == "-X" || word == "--request":
			expectGET = true
		case word == "-XGET" || word == "--request=GET":
		case word == "--fail" || word == "--fail-with-body":
			fail = true
		case word == "--silent" || word == "--show-error" || word == "--location":
		case strings.HasPrefix(word, "-") && len(word) > 1 && strings.Trim(word[1:], "fsSL") == "":
			fail = fail || strings.ContainsRune(word, 'f')
		case !endpoint && releaseOperand(word, variable):
			endpoint = true
		default:
			return false
		}
	}

	return fail && endpoint && !expectGET
}
