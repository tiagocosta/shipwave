//go:build e2e

package e2e

import (
	"context"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

// probe is the answer of a probe of the app.
type probe struct {
	status int
	body   string
}

func (suite *e2eTestSuite) probe(url string) (probe, bool) {
	resp, err := http.Get(url)
	if err != nil {
		return probe{}, false
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return probe{}, false
	}
	return probe{status: resp.StatusCode, body: string(body)}, true
}

// TestProbesLive runs the basic project on a real database: the readiness
// follows the database while the liveness does not, and on SIGTERM the app
// drains for APP_SHUTDOWN_DELAY, the readiness answering 503 while the routes
// are still served, before it stops.
func (suite *e2eTestSuite) TestProbesLive() {
	testcontainers.SkipIfProviderIsNotHealthy(suite.T())
	ctx := context.Background()
	pg, err := postgres.Run(ctx, "postgres:16-alpine",
		postgres.WithDatabase("shop"), postgres.WithUsername("postgres"), postgres.WithPassword("password"),
		postgres.BasicWaitStrategies())
	testcontainers.CleanupContainer(suite.T(), pg)
	suite.Require().NoError(err)
	host, err := pg.Host(ctx)
	suite.Require().NoError(err)
	port, err := pg.MappedPort(ctx, "5432/tcp")
	suite.Require().NoError(err)

	binary := filepath.Join(suite.T().TempDir(), "shop")
	res := suite.goTool(suite.basic, "build", "-o", binary, "./cmd")
	suite.Require().Zero(res.code, res.out)

	httpPort := freePort(suite)
	var logs syncBuffer
	app := exec.Command(binary)
	app.Dir = suite.basic // the app reads its .env; the variables below win over it
	app.Env = append(suite.env(),
		"DATABASE_TYPE=postgres",
		"DATABASE_HOST="+host,
		"DATABASE_PORT="+port.Port(),
		"DATABASE_NAME=shop",
		"CACHE=", // no Redis of the machine
		"HTTP_SERVER_PORT="+httpPort,
		"APP_SHUTDOWN_DELAY=2s",
		"LOG_FORMAT=json",
	)
	app.Stdout, app.Stderr = &logs, &logs
	suite.Require().NoError(app.Start())
	stopped := false
	defer func() {
		if !stopped {
			_ = app.Process.Kill()
			_ = app.Wait()
		}
	}()

	base := "http://127.0.0.1:" + httpPort
	var ready probe
	suite.Require().Eventually(func() bool {
		var ok bool
		ready, ok = suite.probe(base + "/readyz")
		return ok
	}, 30*time.Second, 100*time.Millisecond, "the app does not answer: %s", &logs)
	suite.Equal(http.StatusOK, ready.status, ready.body)
	suite.JSONEq(`{"data":{"status":"ready","checks":{"database":"up","cache":"disabled"}}}`, ready.body)

	// the database goes away: the app is not ready, but alive
	stopTimeout := 5 * time.Second
	suite.Require().NoError(pg.Stop(ctx, &stopTimeout))
	ready, ok := suite.probe(base + "/readyz")
	suite.Require().True(ok)
	suite.Equal(http.StatusServiceUnavailable, ready.status, ready.body)
	suite.JSONEq(`{"data":{"status":"not_ready","checks":{"database":"down","cache":"disabled"}}}`, ready.body)
	live, ok := suite.probe(base + "/livez")
	suite.Require().True(ok)
	suite.Equal(http.StatusOK, live.status, "a restart would not bring the database back")

	// SIGTERM: draining for 2s, still serving, then it stops
	signaled := time.Now()
	suite.Require().NoError(app.Process.Signal(syscall.SIGTERM))
	suite.Require().Eventually(func() bool {
		ready, ok := suite.probe(base + "/readyz")
		return ok && ready.status == http.StatusServiceUnavailable && ready.body == `{"data":{"status":"draining"}}`+"\n"
	}, time.Second, 20*time.Millisecond, "the readiness does not drain: %s", &logs)
	welcome, ok := suite.probe(base + "/api/v1/welcome")
	suite.Require().True(ok, "still serving while draining")
	suite.Equal(http.StatusOK, welcome.status)

	suite.Require().NoError(app.Wait(), logs.String())
	stopped = true
	suite.GreaterOrEqual(time.Since(signaled), 2*time.Second, "it waited APP_SHUTDOWN_DELAY")
	out := logs.String()
	suite.Contains(out, `"msg":"draining"`, out)
	suite.Contains(out, `"msg":"http server exited cleanly"`, out)
}
