//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The steps "make entity" prints are the code the user pastes: pasted as they
// are, in a project of each router, with and without the auth, the project
// builds and its tests pass, the routes test included.
func (suite *e2eTestSuite) TestMakeEntityNextSteps() {
	projects := map[string]string{"shop": suite.basic, "store": suite.auth}
	for name := range suite.routerProjects {
		projects[name] = filepath.Join(suite.workDir, name)
	}

	for name, dir := range projects {
		suite.Run(name, func() {
			// a copy, so the other tests build the project as it was generated
			copied := filepath.Join(suite.T().TempDir(), name)
			suite.Require().NoError(os.CopyFS(copied, os.DirFS(dir)))
			suite.makeEntityAndPasteSteps(copied)
		})
	}
}

func (suite *e2eTestSuite) makeEntityAndPasteSteps(dir string) {
	res := suite.shipwaveCli(dir, "make", "entity", "trucks")
	suite.Require().Zero(res.code, res.out)
	steps := entitySteps(res.out)
	suite.Require().NotEmpty(steps["wire"], res.out)
	suite.Require().NotEmpty(steps["imports"], res.out)
	suite.Require().Len(steps["field"], 1, res.out)
	suite.Require().Len(steps["routes"], 5, res.out)

	suite.paste(dir, "internal/framework/engine/engine.go", func(engine string) string {
		for _, imp := range steps["imports"] {
			if !strings.Contains(engine, regexp.MustCompile(`"[^"]+"`).FindString(imp)) {
				engine = strings.Replace(engine, "import (\n", "import (\n\t"+imp+"\n", 1)
			}
		}
		start := strings.Index(engine, "func (app *App) initHandlers() {")
		end := start + strings.Index(engine[start:], "\n}\n")
		return engine[:end] + "\n" + indent(steps["wire"]) + engine[end:]
	})

	suite.paste(dir, "internal/framework/http/routes/routes.go", func(routes string) string {
		routes = strings.Replace(routes, "type Handlers struct {\n", "type Handlers struct {\n"+indent(steps["field"])+"\n", 1)
		for _, anchor := range []string{`protected.POST("/auth/logout"`, `protected.Post("/auth/logout"`, `public.GET("/welcome"`, `v1.Get("/welcome"`} {
			if at := strings.Index(routes, anchor); at >= 0 {
				return routes[:at] + strings.Join(steps["routes"], "\n") + "\n" + routes[at:]
			}
		}
		suite.Fail("no place for the routes in routes.go")
		return routes
	})

	auth := len(steps["pin"]) > 0
	if auth {
		suite.Require().Len(steps["pin"], 5, res.out)
		suite.Require().Len(steps["prefix"], 1, res.out)
		suite.paste(dir, "internal/framework/http/routes/routes_test.go", func(test string) string {
			test = strings.Replace(test, "var protectedRoutes = []string{\n", "var protectedRoutes = []string{\n"+indent(steps["pin"])+"\n", 1)
			return strings.Replace(test, "var resourcePrefixes = []string{}", "var resourcePrefixes = []string{\n"+indent(steps["prefix"])+"\n}", 1)
		})
	}

	// a project without the auth gets gorm with its first entity
	suite.Require().Zero(suite.goTool(dir, "mod", "tidy").code)
	for _, args := range [][]string{
		{"build", "./..."},
		{"vet", "./..."},
		{"test", "-count=1", "./internal/usecase/...", "./internal/framework/http/...", "./internal/framework/engine/..."},
	} {
		res := suite.goTool(dir, args...)
		suite.Zero(res.code, "go %s:\n%s", strings.Join(args, " "), res.out)
	}
}

func (suite *e2eTestSuite) paste(dir, rel string, change func(string) string) {
	path := filepath.Join(dir, rel)
	original, err := os.ReadFile(path)
	suite.Require().NoError(err)
	suite.Require().NoError(os.WriteFile(path, []byte(change(string(original))), 0o644))
}

func indent(lines []string) string {
	return "\t" + strings.Join(lines, "\n\t")
}

// entitySteps reads, from the output of "make entity", the lines of each
// step: wire and imports (the engine), field and routes (routes.go), pin and
// prefix (routes_test.go, with the auth).
func entitySteps(out string) map[string][]string {
	steps := map[string][]string{}
	section := ""
	for line := range strings.SplitSeq(out, "\n") {
		switch {
		case strings.Contains(line, "create the handler in initHandlers"):
			section = "wire"
		case strings.Contains(line, "with the imports:"):
			section = "imports"
		case strings.Contains(line, "add its field to Handlers"):
			section = "field"
		case strings.Contains(line, "register the routes in RegisterRoutes"):
			section = "routes"
		case strings.Contains(line, "pin them in routes_test.go"):
			section = "pin"
		case strings.Contains(line, "and in resourcePrefixes"):
			section = "prefix"
		case section != "" && strings.HasPrefix(line, "\t\t"):
			// the lines keep the indentation they have past the step's
			steps[section] = append(steps[section], strings.TrimPrefix(line, "\t\t"))
		case !strings.HasPrefix(line, "\t"):
			section = ""
		}
	}
	return steps
}
