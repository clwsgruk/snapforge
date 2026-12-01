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
	"slices"
	"strconv"
	"strings"
	"testing"
)

const internalImport = "github.com/clwsgruk/snapforge/internal/"

// These packages define records, storage, or data reads that must remain
// independent of workflow workers and browser composition.
var independentDependencies = map[string][]string{
	"databranch":    {"operation", "snapshot"},
	"github":        {},
	"ledger":        {"github", "observation", "operation", "snapshot"},
	"observation":   {},
	"operation":     {"observation"},
	"snapshot":      {"observation", "operation"},
	"workerprocess": {"operation"},
}

func TestPackageStructure(t *testing.T) {
	t.Parallel()
	root := internalRoot(t)

	for _, name := range []string{"features", "application", "domain", "infrastructure", "platform", "presentation", "api", "types", "common", "util", "utils", "helpers"} {
		_, statErr := os.Stat(filepath.Join(root, name))
		if !os.IsNotExist(statErr) {
			t.Errorf("internal/%s must not exist; use a named capability package", name)
		}
	}

	assertFileSizes(t, root, "internal")
	assertFileSizes(t, filepath.Join(filepath.Dir(root), "cmd"), "cmd")
}

func TestPackageDependencyBoundaries(t *testing.T) {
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

func importPath(spec *ast.ImportSpec) string {
	value, err := strconv.Unquote(spec.Path.Value)
	if err != nil {
		return spec.Path.Value
	}

	return value
}

func dependencyDiagnostic(source, imported string) string {
	targetPath, internal := strings.CutPrefix(imported, internalImport)
	if !internal {
		return ""
	}

	sourcePackage, _, _ := strings.Cut(source, "/")

	targetPackage, _, _ := strings.Cut(targetPath, "/")
	if sourcePackage == targetPackage {
		return ""
	}

	if targetPackage == "dashboard" {
		return "internal services must be independent of the browser server"
	}

	if allowed, independent := independentDependencies[sourcePackage]; independent && !slices.Contains(allowed, targetPackage) {
		return "independent package may import only its declared dependencies"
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
