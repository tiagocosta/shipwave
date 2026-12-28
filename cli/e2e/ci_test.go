//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

// actionlint checks the workflows of GitHub Actions: their syntax, the
// expressions and the inputs of the actions.
const actionlint = "github.com/rhysd/actionlint/cmd/actionlint@v1.7.12"

// TestCIWorkflow checks the workflow of a project with actionlint, and runs
// the step that names its images as GitHub runs it, with bash: for a tag and
// for a commit of a branch, with an owner in uppercase.
func (suite *e2eTestSuite) TestCIWorkflow() {
	workflow := filepath.Join(suite.basic, ".github", "workflows", "ci.yml")
	res := suite.goTool(suite.basic, "run", actionlint, workflow)
	suite.Require().Zero(res.code, res.out)

	content, err := os.ReadFile(workflow)
	suite.Require().NoError(err)
	var wf struct {
		Jobs map[string]struct {
			Steps []struct{ Name, Run string }
		}
	}
	suite.Require().NoError(yaml.Unmarshal(content, &wf))
	var script string
	for _, step := range wf.Jobs["images"].Steps {
		if step.Name == "Name the images" {
			script = step.Run
		}
	}
	suite.Require().NotEmpty(script)

	for _, tc := range []struct {
		refType, refName, want string
	}{
		{"tag", "v1.2.0", "IMAGE=ghcr.io/acme/shop\nVERSION=v1.2.0\n"},
		{"branch", "main", "IMAGE=ghcr.io/acme/shop\nVERSION=sha-0a1b2c3\n"},
	} {
		githubEnv := filepath.Join(suite.T().TempDir(), "github_env")
		res := suite.execEnv(suite.basic, []string{
			"GITHUB_REF_TYPE=" + tc.refType, "GITHUB_REF_NAME=" + tc.refName,
			"GITHUB_SHA=0a1b2c3d4e5f", "GITHUB_REPOSITORY=Acme/Shop", "GITHUB_ENV=" + githubEnv,
		}, "bash", "-e", "-c", script)
		suite.Require().Zero(res.code, res.out)
		got, err := os.ReadFile(githubEnv)
		suite.Require().NoError(err)
		suite.Equal(tc.want, string(got), tc.refType)
	}
}

// TestMakeLint runs make lint on a project: clean as generated, it fails on a
// file out of gofmt and on a modernize hint, but not on a hint in the code
// protoc generates.
func (suite *e2eTestSuite) TestMakeLint() {
	res := suite.exec(suite.basic, "make", "lint")
	suite.Require().Zero(res.code, res.out)
	suite.Contains(res.out, "lint ok")

	write := func(rel, content string) {
		path := filepath.Join(suite.basic, rel)
		suite.Require().NoError(os.MkdirAll(filepath.Dir(path), 0o755))
		suite.Require().NoError(os.WriteFile(path, []byte(content), 0o644))
		suite.T().Cleanup(func() { _ = os.RemoveAll(filepath.Join(suite.basic, "internal", "lintcheck")) })
	}
	hint := "package lintcheck\n\n// Values has an old-style empty interface.\nfunc Values() []interface{} { return nil }\n"

	write("internal/lintcheck/values.pb.go", hint)
	res = suite.exec(suite.basic, "make", "lint")
	suite.Zero(res.code, "a hint in the generated gRPC code:\n%s", res.out)

	write("internal/lintcheck/values.go", strings.Replace(hint, "Values", "Others", 2))
	res = suite.exec(suite.basic, "make", "lint")
	suite.NotZero(res.code, res.out)
	suite.Contains(res.out, "values.go:4:")
	suite.Contains(res.out, "interface{} can be replaced by any")
	suite.NotContains(res.out, "values.pb.go")

	write("internal/lintcheck/values.go", "package lintcheck\nvar  x = 1\n")
	res = suite.exec(suite.basic, "make", "lint")
	suite.NotZero(res.code, res.out)
	suite.Contains(res.out, "not gofmt-formatted:\ninternal/lintcheck/values.go")
}

// TestMakeCI runs the checks of the CI on a project. govulncheck must run,
// but what it finds depends on the Go of the machine and on the day: it is
// logged, not checked; make ci runs here without it (-o vuln), to check the
// rest, the tests with the race detector included.
func (suite *e2eTestSuite) TestMakeCI() {
	res := suite.exec(suite.basic, "make", "vuln")
	ran := strings.Contains(res.out, "No vulnerabilities found.") || strings.Contains(res.out, "Your code is affected by")
	suite.Require().True(ran, "govulncheck did not run:\n%s", res.out)
	if res.code != 0 {
		suite.T().Logf("govulncheck found vulnerabilities, fixed by a newer Go or dependency:\n%s", res.out)
	}

	res = suite.exec(suite.basic, "make", "-o", "vuln", "ci")
	suite.Require().Zero(res.code, res.out)
	suite.Contains(res.out, "lint ok")
	suite.Contains(res.out, "go test -race -count=1 ./...")
	suite.NotContains(res.out, "govulncheck")
}
