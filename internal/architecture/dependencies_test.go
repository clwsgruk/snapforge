// Package architecture_test checks repository-wide package dependency invariants.
package architecture_test

import (
	"bufio"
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

const internalImport = "github.com/clwsgruk/snapcrafters-monitor/internal/"

var allowedFeatureDependencies = map[string]map[string]bool{
	"monitor":        {"action": true, "classification": true, "collection": true, "decision": true},
	"remediation":    {"action": true},
	"workflowrepair": {"action": true},
}

func TestFeatureFirstStructure(t *testing.T) {
	t.Parallel()
	root := internalRoot(t)

	for _, name := range []string{"application", "domain", "infrastructure", "platform", "presentation", "utils", "helpers"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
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
			assertAllowedDependency(t, relative, importPath(spec))
		}
	})
}

func TestGoogleGoStyleConventions(t *testing.T) {
	t.Parallel()
	internal := internalRoot(t)
	for _, root := range []string{internal, filepath.Join(filepath.Dir(internal), "cmd")} {
		walkGoFiles(t, root, func(path, relative string) {
			parsed, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				t.Errorf("parse %s: %v", relative, err)
				return
			}
			ast.Inspect(parsed, func(node ast.Node) bool {
				switch value := node.(type) {
				case *ast.FuncDecl:
					if value.Recv != nil {
						for _, field := range value.Recv.List {
							for _, name := range field.Names {
								if len(name.Name) > 2 {
									t.Errorf("%s: receiver %q must be a one- or two-letter type abbreviation", relative, name.Name)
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
						t.Errorf("%s: tests must derive base contexts from t.Context()", relative)
					}
					if qualifier != nil && qualifier.Name == "reflect" && selector.Sel.Name == "DeepEqual" {
						t.Errorf("%s: use a type-appropriate comparison instead of reflect.DeepEqual", relative)
					}
					if qualifier != nil && qualifier.Name == "t" && selector.Sel.Name == "Fatal" && len(value.Args) == 1 {
						if _, bare := value.Args[0].(*ast.Ident); bare {
							t.Errorf("%s: t.Fatal with a bare value must identify the failed operation", relative)
						}
					}
				}
				return true
			})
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
		if countLines(t, path) > 500 {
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
		if err := file.Close(); err != nil {
			t.Errorf("close %s: %v", path, err)
		}
	}()
	scanner := bufio.NewScanner(file)
	lines := 0
	for scanner.Scan() {
		lines++
	}
	if err := scanner.Err(); err != nil {
		t.Errorf("scan %s: %v", path, err)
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

func assertAllowedDependency(t *testing.T, source, imported string) {
	t.Helper()
	if !strings.HasPrefix(imported, internalImport) {
		return
	}
	sourceParts := strings.Split(source, "/")
	targetParts := strings.Split(strings.TrimPrefix(imported, internalImport), "/")

	if sourceParts[0] != "features" && sourceParts[0] != "httpserver" && targetParts[0] == "features" {
		t.Errorf("%s: shared packages must not import feature package %s", source, imported)
		return
	}
	if sourceParts[0] == "features" && targetParts[0] == "httpserver" {
		t.Errorf("%s: feature packages must not import the HTTP adapter", source)
		return
	}
	if len(sourceParts) < 2 || sourceParts[0] != "features" || len(targetParts) < 2 || targetParts[0] != "features" {
		return
	}
	sourceFeature, targetFeature := sourceParts[1], targetParts[1]
	if sourceFeature != targetFeature && !allowedFeatureDependencies[sourceFeature][targetFeature] {
		t.Errorf("%s: undeclared cross-feature dependency on %s", source, imported)
	}
}
