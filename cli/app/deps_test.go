package app

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
)

// The CLI reads the project's .env by itself: it must not depend on the
// internal packages of the module, which belong to its tests.
type depsTestSuite struct {
	suite.Suite
	moduleDir string
}

func TestDepsTestSuite(t *testing.T) {
	suite.Run(t, new(depsTestSuite))
}

func (suite *depsTestSuite) SetupTest() {
	dir, err := filepath.Abs(filepath.Join("..", ".."))
	suite.Require().NoError(err)
	suite.moduleDir = dir
}

// imports returns the imports of the non-test Go files of the package at
// importPath, a package of ShipwaveModule.
func (suite *depsTestSuite) imports(importPath string) []string {
	rel := strings.TrimPrefix(strings.TrimPrefix(importPath, ShipwaveModule), "/")
	dir := filepath.Join(suite.moduleDir, filepath.FromSlash(rel))
	entries, err := os.ReadDir(dir)
	suite.Require().NoError(err, importPath)

	var imports []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, name), nil, parser.ImportsOnly)
		suite.Require().NoError(err, name)
		for _, imp := range file.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			suite.Require().NoError(err)
			imports = append(imports, path)
		}
	}
	return imports
}

// deps returns the packages of ShipwaveModule that the package at root needs,
// directly or not, each with the package that imports it.
func (suite *depsTestSuite) deps(root string) map[string]string {
	importedBy := map[string]string{root: ""}
	queue := []string{root}
	for len(queue) > 0 {
		pkg := queue[0]
		queue = queue[1:]
		for _, imp := range suite.imports(pkg) {
			if imp != ShipwaveModule && !strings.HasPrefix(imp, ShipwaveModule+"/") {
				continue
			}
			if _, seen := importedBy[imp]; !seen {
				importedBy[imp] = pkg
				queue = append(queue, imp)
			}
		}
	}
	return importedBy
}

func (suite *depsTestSuite) TestTheCLIDoesNotDependOnTheFrameworkInternals() {
	deps := suite.deps(ShipwaveModule)

	suite.Contains(deps, ShipwaveModule+"/cli/app", "the walk must reach the CLI's packages")
	suite.Contains(deps, ShipwaveModule+"/pkg/env")
	for pkg, importedBy := range deps {
		suite.False(strings.HasPrefix(pkg, ShipwaveModule+"/internal/"), "%s imports %s", importedBy, pkg)
	}
}
