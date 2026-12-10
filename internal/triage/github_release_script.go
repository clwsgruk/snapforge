package triage

import (
	"regexp"
	"strings"

	"github.com/clwsgruk/snapforge/internal/observation"
	"mvdan.cc/sh/v3/syntax"
)

var (
	shellVariable      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	recipeVersionGuard = regexp.MustCompile(`^grep -q '\^version: [0-9]+\\\.' (snap/)?snapcraft\.yaml$`)
)

// Accept a direct curl lookup, optionally assigned through command
// substitution and piped through jq. A simple assignment immediately before
// the lookup may supply its URL. Unknown commands can make their own requests.
func releaseScriptEvidence(lines []string, script string, pipefail bool, exitCode string) []string {
	file, err := syntax.NewParser().Parse(strings.NewReader(script), "")
	if err != nil || len(file.Stmts) == 0 || strings.Contains(script, "curl: (") {
		return nil
	}

	stmts := file.Stmts
	// These setup forms precede the fetch in published sync scripts.
	// Inspect complete statements so a later flag or extra command cannot
	// change the meaning of an otherwise familiar prefix.
	for len(stmts) > 0 {
		setup := scriptText(script, stmts[0])
		if !releaseSetup(setup) {
			break
		}

		if setup == "set -euo pipefail" {
			pipefail = true
		}

		stmts = stmts[1:]
	}

	if len(stmts) == 0 {
		return nil
	}

	variable := releaseURLAssignment(scriptText(script, stmts[0]))

	evidence := []string{}
	if variable != "" {
		evidence = append(evidence, lines[stmts[0].Pos().Line()-1])
		stmts = stmts[1:]
	}

	if len(stmts) == 0 {
		return nil
	}

	curl := lookupStatement(stmts[0], pipefail, exitCode)
	if curl == nil || !readOnlyReleaseCurl(curl, script, variable) {
		return nil
	}

	for _, stmt := range stmts {
		if !onlyLocalCommands(stmt, curl) {
			return nil
		}
	}

	return append(evidence, lines[curl.Pos().Line()-1:curl.End().Line()]...)
}

func scriptText(script string, node syntax.Node) string {
	return script[node.Pos().Offset():node.End().Offset()]
}

func releaseSetup(stmt string) bool {
	switch stmt {
	case "set -euo pipefail",
		`CURRENT_VERSION=$(awk '/^version:/ {print $2; exit}' snap/snapcraft.yaml)`:
		return true
	}

	return recipeVersionGuard.MatchString(stmt)
}

// Only a foreground, unhandled lookup can explain the terminating status.
// With errexit, failure propagates through a scalar assignment. A pipeline
// additionally requires pipefail so jq cannot mask a failed download.
func lookupStatement(stmt *syntax.Stmt, pipefail bool, exitCode string) *syntax.CallExpr {
	if guard, ok := plainCommand(stmt).(*syntax.BinaryCmd); ok && guard.Op == syntax.OrStmt {
		exit, ok := plainCommand(guard.Y).(*syntax.CallExpr)
		if !ok || len(exit.Assigns) != 0 || len(exit.Args) != 2 || exit.Args[0].Lit() != "exit" || exit.Args[1].Lit() != exitCode {
			return nil
		}

		stmt = guard.X
	}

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

	for {
		pipe, ok := plainCommand(stmt).(*syntax.BinaryCmd)
		if !ok {
			break
		}

		if !pipefail || pipe.Op != syntax.Pipe {
			return nil
		}

		right, ok := plainCommand(pipe.Y).(*syntax.CallExpr)
		if !ok || len(right.Assigns) != 0 || len(right.Args) == 0 || (right.Args[0].Lit() != "jq" && !releaseSortFilter(right)) {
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

// The update pipelines use these fixed filters. Other options may launch
// a helper or consume additional inputs.
func releaseSortFilter(call *syntax.CallExpr) bool {
	if len(call.Args) != 2 {
		return false
	}

	switch call.Args[0].Lit() {
	case "sort":
		return call.Args[1].Lit() == "-V" || call.Args[1].Lit() == "-rV"
	case "head", "tail":
		return call.Args[1].Lit() == "-n1"
	}

	return false
}

func onlyLocalCommands(stmt *syntax.Stmt, curl *syntax.CallExpr) bool {
	valid := true

	syntax.Walk(stmt, func(node syntax.Node) bool {
		switch cmd := node.(type) {
		case *syntax.FuncDecl, *syntax.DeclClause:
			valid = false
		case *syntax.CallExpr:
			valid = valid && (cmd == curl || localVersionCommand(cmd))
		}

		return valid
	})

	return valid
}

func localVersionCommand(call *syntax.CallExpr) bool {
	if len(call.Args) == 0 {
		return true
	}

	switch call.Args[0].Lit() {
	case "jq", "sed", "echo", "printf", "test", "[", "exit", ":":
		return true
	}

	return releaseSortFilter(call)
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

	return observation.PublicReleaseURL(word)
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
