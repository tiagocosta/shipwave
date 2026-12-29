//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/testcontainers/testcontainers-go"
)

// TestLoadLive runs make load on projects: the images of make docker-build
// on the stack of loadtest/compose.yaml, in a compose project of its own,
// with the smoke scenario of k6 in steps. A run within the limits passes and
// writes its results; one over them fails make load. The stack publishes no
// port and leaves the compose project of the folder alone; make load-down
// removes it with its volumes.
func (suite *e2eTestSuite) TestLoadLive() {
	testcontainers.SkipIfProviderIsNotHealthy(suite.T())
	_, full := suite.messagingProjects()

	for _, dir := range []string{suite.basic, full} {
		suite.Run(filepath.Base(dir), func() {
			suite.load(dir)
		})
	}
}

func (suite *e2eTestSuite) load(dir string) {
	project := filepath.Base(dir)
	image := "e2e-load-" + project
	env := []string{"IMAGE=" + image, "VERSION=e2e"}
	suite.T().Cleanup(func() {
		_ = suite.execEnv(dir, env, "make", "load-down")
		_ = suite.exec(dir, "docker", "rmi", image+":e2e", image+"-migrate:e2e")
		_ = os.RemoveAll(filepath.Join(dir, "loadtest", "results"))
	})
	containers := func(composeProject string) string {
		res := suite.exec(dir, "docker", "ps", "-a", "-q", "--filter", "label=com.docker.compose.project="+composeProject)
		suite.Require().Zero(res.code, res.out)
		return strings.TrimSpace(res.out)
	}
	suite.Require().Empty(containers(project), "no stack of the folder before the run")

	res := suite.execEnv(dir, append(env, "RATES=20,40", "STEP=3"), "make", "load")
	suite.Require().Zero(res.code, res.out)
	suite.Contains(res.out, "scenario smoke: 20, 40 requests/s, 3s each; limits p99 < 500 ms, failures <= 1%")
	// a row per step and request: its count, all answered with a 2xx, about
	// half of rate x 3s each, as the requests alternate
	for _, want := range []struct {
		step, rate int
		name       string
	}{{0, 20, "livez"}, {0, 20, "readyz"}, {1, 40, "livez"}, {1, 40, "readyz"}} {
		row := regexp.MustCompile(fmt.Sprintf(`(?m)^\s+%d\s+%d\s+%s\s+(\d+)\s+[\d.]+\s+[\d.]+\s+[\d.]+\s+(\d+)\s+0\s+0\s+0\s+0$`,
			want.step, want.rate, want.name)).FindStringSubmatch(res.out)
		suite.Require().NotNil(row, "the row of %s at step %d:\n%s", want.name, want.step, res.out)
		count, _ := strconv.Atoi(row[1])
		suite.InDelta(want.rate*3/2, count, float64(want.rate)/4, "%s at step %d", want.name, want.step)
		suite.Equal(row[1], row[2], "all of %s answered 2xx", want.name)
	}
	suite.Contains(res.out, "ok: every step within the limits")
	results, err := filepath.Glob(filepath.Join(dir, "loadtest", "results", "smoke-*.json"))
	suite.Require().NoError(err)
	suite.Len(results, 1, "the data of k6, in loadtest/results")
	data, err := os.ReadFile(results[0])
	suite.Require().NoError(err)
	suite.Contains(string(data), `"latency{name:readyz,step:1}"`)
	var summary struct {
		State struct{ TestRunDurationMs float64 }
	}
	suite.Require().NoError(json.Unmarshal(data, &summary))
	suite.GreaterOrEqual(summary.State.TestRunDurationMs, 6000.0, "the steps run one after the other")

	suite.noResponses(dir, env)

	suite.Empty(containers(project), "the stack of docker compose up is not touched")
	suite.NotEmpty(containers(project+"-load"), "the stack of the load runs apart")
	res = suite.exec(dir, "docker", "ps", "--filter", "label=com.docker.compose.project="+project+"-load",
		"--format", "{{.Ports}}")
	suite.Require().Zero(res.code, res.out)
	suite.NotContains(res.out, "->", "no port published on the machine")
	res = suite.exec(dir, "docker", "ps", "--filter", "label=com.docker.compose.project="+project+"-load",
		"--filter", "label=com.docker.compose.service=app", "--format", "{{.ID}}")
	suite.Require().Zero(res.code, res.out)
	logs := suite.exec(dir, "docker", "logs", strings.TrimSpace(res.out))
	suite.Contains(logs.out, `"msg":"starting"`, "the settings of production: JSON logs")
	suite.NotContains(logs.out, `"msg":"http request"`, "LOG_REQUESTS=failed: no record of the fine requests")
	suite.NotContains(logs.out, `"level":"ERROR"`)

	res = suite.execEnv(dir, append(env, "RATES=10", "STEP=2", "P99_MS=0"), "make", "load")
	suite.NotZero(res.code, res.out)
	suite.Contains(res.out, "FAILED: step 0 (10/s): p99 ")

	res = suite.execEnv(dir, append(env, "SCENARIO=nope"), "make", "load")
	suite.NotZero(res.code, res.out)
	suite.Contains(res.out, "loadtest/k6/nope.js is missing")

	if _, err := os.Stat(filepath.Join(dir, "loadtest", "k6", "login.js")); err == nil {
		suite.loadAuth(dir, env)
	} else {
		suite.NoFileExists(filepath.Join(dir, "loadtest", "seed", "users.sql"), "no users without the auth")
	}

	res = suite.execEnv(dir, env, "make", "load-down")
	suite.Require().Zero(res.code, res.out)
	suite.Empty(containers(project+"-load"), "make load-down removes the stack")
	res = suite.exec(dir, "docker", "volume", "ls", "-q", "--filter", "label=com.docker.compose.project="+project+"-load")
	suite.Require().Zero(res.code, res.out)
	suite.Empty(strings.TrimSpace(res.out), "and its volumes")
}

// loadAuth runs the scenarios of the auth on the users the stack seeded:
// login, read and refresh answer 2xx at their steps; and the wrong passwords
// of a user past RATE_LIMIT_LOGIN_PER_ACCOUNT get 429s: the 401s and the 429s
// are counted apart, and neither is a failure.
func (suite *e2eTestSuite) loadAuth(dir string, env []string) {
	project := filepath.Base(dir)
	res := suite.exec(dir, "docker", "ps", "-a", "--filter", "label=com.docker.compose.project="+project+"-load",
		"--filter", "label=com.docker.compose.service=seed", "--format", "{{.Status}}")
	suite.Require().Zero(res.code, res.out)
	suite.Contains(res.out, "Exited (0)", "the users seeded, after the migrations")

	for _, run := range []struct {
		scenario, rates string
		rows            []string
	}{
		{"login", "2", []string{"login"}},
		{"read", "20", []string{"me"}},
		{"refresh", "20", []string{"refresh"}},
		{"read", "20", []string{"me"}}, // again: other users, so no limit per account
	} {
		res = suite.execEnv(dir, append(env, "SCENARIO="+run.scenario, "RATES="+run.rates, "STEP=3"), "make", "load")
		suite.Require().Zero(res.code, "%s:\n%s", run.scenario, res.out)
		suite.Contains(res.out, "ok: every step within the limits", run.scenario)
		if run.scenario == "refresh" {
			suite.Regexp(`(?m)^\s+0\s+20\s+login\s+0\s`, res.out, "the logins are in setup, out of the steps")
		}
		for _, name := range run.rows {
			row := regexp.MustCompile(`(?m)^\s+0\s+` + run.rates + `\s+` + name + `\s+(\d+)\s+\S+\s+\S+\s+\S+\s+(\d+)\s+0\s+0\s+0\s+0$`).
				FindStringSubmatch(res.out)
			suite.Require().NotNil(row, "%s, the row of %s:\n%s", run.scenario, name, res.out)
			suite.NotEqual("0", row[1], "%s: %s", run.scenario, name)
			suite.Equal(row[1], row[2], "%s: all of %s answered 2xx", run.scenario, name)
		}
	}

	// one user, ten wrong passwords: the limit per account answers the last 429;
	// what is checked is the count of each answer, not the latency, which the
	// queue of bcrypt pushes past the 500 ms of P99_MS on a CI runner of 2 CPUs
	scripts := suite.T().TempDir()
	suite.Require().NoError(os.WriteFile(filepath.Join(scripts, "same.js"), []byte(`import http from 'k6/http';
import exec from 'k6/execution';
import { options as stepOptions, record, summary } from '/scripts/lib.js';
import { API, email } from '/scripts/auth.js';
export const options = stepOptions(['login']);
export default function () {
  if (exec.scenario.iterationInTest >= 10) return;
  record('login', http.post(API + '/auth/login', JSON.stringify({ email: email(1999), password: 'wrong' }),
    { headers: { 'Content-Type': 'application/json', 'X-Forwarded-For': '100.1.1.' + exec.scenario.iterationInTest } }));
}
export const handleSummary = summary(['login']);
`), 0o644))
	res = suite.execEnv(dir, env, "docker", "compose", "-p", project+"-load", "-f", "docker-compose.yml", "-f", "loadtest/compose.yaml",
		"--profile", "app", "--profile", "load", "run", "--rm", "--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()),
		"-e", "SCENARIO=same", "-e", "RATES=5", "-e", "STEP=3", "-e", "P99_MS=10000", "-v", scripts+":/t:ro", "-v", suite.T().TempDir()+":/results",
		"k6", "run", "--quiet", "/t/same.js")
	suite.Require().Zero(res.code, "a 429 is no failure:\n%s", res.out)
	row := regexp.MustCompile(`(?m)^\s+0\s+5\s+login\s+10\s+\S+\s+\S+\s+\S+\s+0\s+(\d+)\s+(\d+)\s+0\s+0$`).FindStringSubmatch(res.out)
	suite.Require().NotNil(row, res.out)
	suite.Equal("5", row[1], "the others, in the column of 429")
	suite.Equal("5", row[2], "RATE_LIMIT_LOGIN_PER_ACCOUNT of config.env, 5/15m: five 401s")
}

// noResponses runs, on the stack of the load and with lib.js of the
// project, a scenario where two requests in three get no response (a closed
// port of the app) and the third does (/livez): those are counted apart, as
// failures over MAX_ERROR_RATE, and the run fails; their duration, which is
// none, is kept out of the latency, so the p50 of the step is that of /livez.
func (suite *e2eTestSuite) noResponses(dir string, env []string) {
	project := filepath.Base(dir)
	scripts := suite.T().TempDir()
	results := suite.T().TempDir()
	suite.Require().NoError(os.WriteFile(filepath.Join(scripts, "down.js"), []byte(`import http from 'k6/http';
import exec from 'k6/execution';
import { options as stepOptions, record, summary } from '/scripts/lib.js';
export const options = stepOptions(['up', 'down']);
export default function () {
  if (exec.scenario.iterationInTest % 3 === 0) {
    record('up', http.get('http://app:4000/livez', { tags: { name: 'up' } }));
  } else {
    record('down', http.get('http://app:1/', { tags: { name: 'down' } }));
  }
}
export const handleSummary = summary(['up', 'down']);
`), 0o644))
	res := suite.execEnv(dir, env, "docker", "compose", "-p", project+"-load", "-f", "docker-compose.yml", "-f", "loadtest/compose.yaml",
		"--profile", "app", "--profile", "load", "run", "--rm", "--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()),
		"-e", "SCENARIO=down", "-e", "RATES=30", "-e", "STEP=2", "-v", scripts+":/t:ro", "-v", results+":/results",
		"k6", "run", "--quiet", "/t/down.js")
	suite.NotZero(res.code, res.out)
	row := func(name, columns string) []string {
		found := regexp.MustCompile(`(?m)^\s+0\s+30\s+` + name + `\s+(\d+)\s+\S+\s+\S+\s+\S+\s+` + columns + `$`).FindStringSubmatch(res.out)
		suite.Require().NotNil(found, "the row of %s:\n%s", name, res.out)
		return found
	}
	up := row("up", `(\d+)\s+0\s+0\s+0\s+0`)
	suite.Equal(up[1], up[2], "/livez answered 2xx")
	down := row("down", `0\s+0\s+0\s+0\s+(\d+)`)
	suite.NotEqual("0", down[1])
	suite.Equal(down[1], down[2], "every request to the closed port in the column of no response")
	suite.Regexp(`FAILED: step 0 \(30/s\): 6\d\.\d\d% failed, over 1%`, res.out)

	files, err := filepath.Glob(filepath.Join(results, "down-*.json"))
	suite.Require().NoError(err)
	suite.Require().Len(files, 1)
	data, err := os.ReadFile(files[0])
	suite.Require().NoError(err)
	var summary struct {
		Metrics map[string]struct{ Values map[string]float64 }
	}
	suite.Require().NoError(json.Unmarshal(data, &summary))
	suite.Greater(summary.Metrics["latency{step:0}"].Values["p(50)"], 0.0,
		"the requests with no response are not in the latency")
}
