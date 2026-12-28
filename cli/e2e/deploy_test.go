//go:build e2e

package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/testcontainers/testcontainers-go"
)

// composeOverride runs the services of docker-compose.yml without the ports
// and the folders of the machine, so a project of the test runs beside the
// containers of the machine (a postgres on 5432...) and leaves no file of
// theirs; the app is published on a free port of 127.0.0.1. It names only the
// services of the project: a service it names would be created.
func composeOverride(services []string) string {
	var b strings.Builder
	b.WriteString("services:\n")
	for _, service := range services {
		switch service {
		case "app":
			b.WriteString(`  app: {ports: !override ["127.0.0.1::4000"]}` + "\n")
		case "migrate":
		default:
			b.WriteString("  " + service + ": {ports: !reset [], volumes: !reset []}\n")
		}
	}
	return b.String()
}

// TestDeployLive builds the images of a project with make docker-build and
// runs them with the app profile of its docker-compose.yml, as
// make start_compose_app does: the migrations run once, from their image, on
// the postgres service, then the app starts on the services, with the
// version of the build, is ready, and stops cleanly. The basic project has no
// migration yet; the messaging one, with auth, has its tables to create and
// RabbitMQ to wait for.
func (suite *e2eTestSuite) TestDeployLive() {
	testcontainers.SkipIfProviderIsNotHealthy(suite.T())
	_, full := suite.messagingProjects()

	for dir, migrated := range map[string][]string{
		suite.basic: {"no migration to apply"},
		full:        {"/u create_messaging_tables", "/u auth_tables"},
	} {
		suite.Run(filepath.Base(dir), func() {
			suite.deploy(dir, migrated)
		})
	}
}

func (suite *e2eTestSuite) deploy(dir string, migrated []string) {
	name := "e2e-deploy-" + filepath.Base(dir)
	env := []string{"IMAGE=" + name, "VERSION=e2e"}
	suite.T().Cleanup(func() {
		_ = suite.exec(dir, "docker", "rmi", name+":e2e", name+"-migrate:e2e")
	})

	res := suite.execEnv(dir, env, "make", "docker-build")
	suite.Require().Zero(res.code, res.out)
	suite.Contains(res.out, "built "+name+":e2e and "+name+"-migrate:e2e")
	suite.NoDirExists(filepath.Join(dir, "vendor"), "the dependencies vendored for the local module are removed")

	var image []struct{ Config struct{ User string } }
	res = suite.exec(dir, "docker", "image", "inspect", name+":e2e")
	suite.Require().Zero(res.code, res.out)
	suite.Require().NoError(json.Unmarshal([]byte(res.out), &image))
	suite.Equal("nonroot:nonroot", image[0].Config.User, "the app does not run as root")

	res = suite.execEnv(dir, env, "docker", "compose", "--profile", "app", "config", "--services")
	suite.Require().Zero(res.code, res.out)
	override := filepath.Join(suite.T().TempDir(), "override.yml")
	suite.Require().NoError(os.WriteFile(override, []byte(composeOverride(strings.Fields(res.out))), 0o644))
	compose := func(args ...string) result {
		return suite.execEnv(dir, env, "docker", append([]string{"compose", "-p", name,
			"-f", "docker-compose.yml", "-f", override, "--profile", "app"}, args...)...)
	}
	suite.T().Cleanup(func() { _ = compose("down", "--remove-orphans") })

	res = compose("up", "-d", "--wait")
	suite.Require().Zero(res.code, res.out)

	res = compose("ps", "-a", "--format", "{{.Service}} {{.State}} {{.ExitCode}}")
	suite.Require().Zero(res.code, res.out)
	suite.Contains(res.out, "migrate exited 0", "the migrations ran once, before the app")
	res = compose("logs", "migrate")
	for _, line := range migrated {
		suite.Contains(res.out, line)
	}

	res = compose("port", "app", "4000")
	suite.Require().Zero(res.code, res.out)
	base := "http://" + strings.TrimSpace(res.out)
	var ready probe
	suite.Require().Eventually(func() bool {
		var ok bool
		ready, ok = suite.probe(base + "/readyz")
		return ok && ready.status == http.StatusOK
	}, 30*time.Second, 200*time.Millisecond, "the app is not ready: %+v", ready)
	suite.Contains(ready.body, `"database":"up"`)
	suite.Contains(ready.body, `"cache":"up"`, "on the redis service")

	res = compose("stop", "app")
	suite.Require().Zero(res.code, res.out)
	res = compose("ps", "-a", "--format", "{{.Service}} {{.ExitCode}}", "app")
	suite.Contains(res.out, "app 0", "a clean stop on SIGTERM")
	res = compose("logs", "--no-log-prefix", "app")
	first, _, _ := strings.Cut(res.out, "\n")
	suite.Contains(first, "msg=starting version=e2e", "the version of the build, in the first log")
	suite.Contains(res.out, `msg="http server exited cleanly"`)
	suite.NotContains(res.out, "level=ERROR")
}
