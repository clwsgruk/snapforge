// Package architecture_test checks repository-wide package dependency invariants.
package architecture_test

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const internalImport = "github.com/clwsgruk/snapforge/internal/"

var allowedFeatureDependencies = map[string]map[string]bool{
	"apply":       {"notification": true, "recovery": true, "remediation": true},
	"collection":  {"triage": true},
	"maintenance": {"collection": true, "notification": true, "recovery": true, "remediation": true, "triage": true, "validation": true},
	"remediation": {"validation": true},
}

// processAdapters are exempt from shared-package consumer counts. The ledger is
// the data-branch persistence adapter used by the publisher process.
var processAdapters = map[string]bool{"github": true, "httpserver": true, "ledger": true, "runner": true}

func TestFeatureFirstStructure(t *testing.T) {
	t.Parallel()
	root := internalRoot(t)

	for _, name := range []string{"application", "domain", "infrastructure", "platform", "presentation", "api", "types", "common", "util", "utils", "helpers"} {
		_, statErr := os.Stat(filepath.Join(root, name))
		if !os.IsNotExist(statErr) {
			t.Errorf("internal/%s must not exist; use feature packages or a named shared capability", name)
		}
	}

	assertFileSizes(t, root, "internal")
	assertFileSizes(t, filepath.Join(filepath.Dir(root), "cmd"), "cmd")
}

func TestPackageDependenciesRespectFeatureBoundaries(t *testing.T) {
	t.Parallel()
	root := internalRoot(t)

	walkGoFiles(t, root, func(path, relative string) {
		if strings.HasSuffix(relative, "_test.go") {
			return
		}

		parsed, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			t.Errorf("parse %s: %v", relative, err)

			return
		}

		for _, spec := range parsed.Imports {
			if diagnostic := dependencyDiagnostic(relative, importPath(spec)); diagnostic != "" {
				t.Errorf("%s: %s", relative, diagnostic)
			}
		}
	})
}

func TestSharedPackagesHaveMultipleConsumers(t *testing.T) {
	t.Parallel()
	internal := internalRoot(t)
	repository := filepath.Dir(internal)
	consumers := make(map[string]map[string]bool)

	walkGoFiles(t, repository, func(path, relative string) {
		if strings.HasSuffix(relative, "_test.go") {
			return
		}

		parsed, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			t.Errorf("parse %s: %v", relative, err)

			return
		}

		for _, spec := range parsed.Imports {
			imported := strings.TrimPrefix(importPath(spec), internalImport)

			parts := strings.Split(imported, "/")
			if imported == importPath(spec) || len(parts) != 1 {
				continue
			}

			if consumers[parts[0]] == nil {
				consumers[parts[0]] = make(map[string]bool)
			}

			consumers[parts[0]][filepath.ToSlash(filepath.Dir(relative))] = true
		}
	})

	entries, err := os.ReadDir(internal)
	if err != nil {
		t.Fatalf("read internal packages: %v", err)
	}

	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || name == "features" || name == "architecture" || processAdapters[name] {
			continue
		}

		if !hasProductionGoFiles(t, filepath.Join(internal, name)) {
			continue
		}

		if len(consumers[name]) < 2 {
			t.Errorf("internal/%s has %d production consumer packages; shared capabilities require at least two", name, len(consumers[name]))
		}
	}
}

// TestRepositoryGoConventions checks lexical guardrails, not full style conformance.
func TestRepositoryGoConventions(t *testing.T) {
	t.Parallel()

	internal := internalRoot(t)
	for _, root := range []string{internal, filepath.Join(filepath.Dir(internal), "cmd")} {
		walkGoFiles(t, root, func(path, relative string) {
			parsed, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				t.Errorf("parse %s: %v", relative, err)

				return
			}

			for _, diagnostic := range repositoryGoDiagnostics(parsed, relative) {
				t.Errorf("%s: %s", relative, diagnostic)
			}
		})
	}
}

func internalRoot(t *testing.T) string {
	t.Helper()

	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolve internal root: %v", err)
	}

	return root
}

func walkGoFiles(t *testing.T, root string, visit func(path, relative string)) {
	t.Helper()

	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if entry.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}

		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}

		visit(path, filepath.ToSlash(relative))

		return nil
	})
	if err != nil {
		t.Fatalf("walk Go files under %s: %v", root, err)
	}
}

func assertFileSizes(t *testing.T, root, prefix string) {
	t.Helper()
	walkGoFiles(t, root, func(path, relative string) {
		if !strings.HasSuffix(relative, "_test.go") && countLines(t, path) > 500 {
			t.Errorf("%s/%s exceeds 500 lines; split it by cohesive responsibility", prefix, relative)
		}
	})
}

func countLines(t *testing.T, path string) int {
	t.Helper()

	file, err := os.Open(path)
	if err != nil {
		t.Errorf("open %s: %v", path, err)

		return 0
	}

	defer func() {
		closeErr := file.Close()
		if closeErr != nil {
			t.Errorf("close %s: %v", path, closeErr)
		}
	}()

	scanner := bufio.NewScanner(file)

	lines := 0
	for scanner.Scan() {
		lines++
	}

	errErr := scanner.Err()
	if errErr != nil {
		t.Errorf("scan %s: %v", path, errErr)
	}

	return lines
}

func hasProductionGoFiles(t *testing.T, path string) bool {
	t.Helper()

	entries, err := os.ReadDir(path)
	if err != nil {
		t.Errorf("read package directory %s: %v", path, err)

		return false
	}

	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".go") && !strings.HasSuffix(entry.Name(), "_test.go") {
			return true
		}
	}

	return false
}

func importPath(spec *ast.ImportSpec) string {
	value, err := strconv.Unquote(spec.Path.Value)
	if err != nil {
		return spec.Path.Value
	}

	return value
}

func dependencyDiagnostic(source, imported string) string {
	if !strings.HasPrefix(imported, internalImport) {
		return ""
	}

	sourceParts := strings.Split(source, "/")
	targetParts := strings.Split(strings.TrimPrefix(imported, internalImport), "/")

	if sourceParts[0] != "features" && sourceParts[0] != "httpserver" && targetParts[0] == "features" {
		return "shared packages must not import feature packages"
	}

	if sourceParts[0] == "features" && targetParts[0] == "httpserver" {
		return "feature packages must not import the HTTP adapter"
	}

	if len(sourceParts) < 2 || sourceParts[0] != "features" || len(targetParts) < 2 || targetParts[0] != "features" {
		return ""
	}

	sourceFeature, targetFeature := sourceParts[1], targetParts[1]
	if sourceFeature != targetFeature && !allowedFeatureDependencies[sourceFeature][targetFeature] {
		return "undeclared cross-feature dependency"
	}

	return ""
}

// repositoryGoDiagnostics deliberately checks spelling, not type identity.
func repositoryGoDiagnostics(parsed *ast.File, relative string) []string {
	var diagnostics []string

	ast.Inspect(parsed, func(node ast.Node) bool {
		switch value := node.(type) {
		case *ast.FuncDecl:
			if value.Recv != nil {
				for _, field := range value.Recv.List {
					for _, name := range field.Names {
						if len(name.Name) > 2 {
							diagnostics = append(diagnostics, fmt.Sprintf("receiver %q must be a one- or two-letter type abbreviation", name.Name))
						}
					}
				}
			}
		case *ast.CallExpr:
			selector, ok := value.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}

			qualifier, _ := selector.X.(*ast.Ident)
			if strings.HasSuffix(relative, "_test.go") && qualifier != nil && qualifier.Name == "context" && selector.Sel.Name == "Background" {
				diagnostics = append(diagnostics, "tests must derive base contexts from t.Context()")
			}

			if qualifier != nil && qualifier.Name == "reflect" && selector.Sel.Name == "DeepEqual" {
				diagnostics = append(diagnostics, "use a type-appropriate comparison instead of reflect.DeepEqual")
			}

			if qualifier != nil && qualifier.Name == "t" && selector.Sel.Name == "Fatal" && len(value.Args) == 1 {
				if _, bare := value.Args[0].(*ast.Ident); bare {
					diagnostics = append(diagnostics, "t.Fatal with a bare value must identify the failed operation")
				}
			}
		}

		return true
	})

	return diagnostics
}
