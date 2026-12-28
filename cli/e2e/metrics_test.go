//go:build e2e

package e2e

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

// prometheusImage is the image of the docker-compose.yml of the projects
// created --with-metrics.
const prometheusImage = "prom/prometheus:v3.17.0"

// metricsProjects creates, once, the projects with --with-metrics: basic,
// and with auth, gRPC, tracing and the chi router.
func (suite *e2eTestSuite) metricsProjects() (basic, auth string) {
	basic = filepath.Join(suite.workDir, "oshop")
	auth = filepath.Join(suite.workDir, "ostore")
	if _, err := os.Stat(basic); err == nil {
		return basic, auth
	}

	res := suite.shipwaveCli(suite.workDir, "new", "oshop", "--with-metrics", "--shipwave-path", suite.shipwaveDir)
	suite.Require().Zero(res.code, res.out)
	res = suite.shipwaveCli(suite.workDir, "new", "github.com/acme/ostore", "--with-auth", "--with-grpc", "--with-tracing",
		"--with-metrics", "--router", "chi", "--shipwave-path", suite.shipwaveDir)
	suite.Require().DirExists(auth, res.out)
	suite.Contains(res.out, "the auth migrations could not be applied", "nothing listens on the database port")
	return basic, auth
}

func (suite *e2eTestSuite) TestMetricsProjects() {
	basic, auth := suite.metricsProjects()

	for _, dir := range []string{basic, auth} {
		suite.FileExists(filepath.Join(dir, "internal/framework/engine/metrics.go"))
		suite.assertProjectWorks(dir)
	}
}

// A project created with --with-metrics only does not depend on the tracing,
// nor on gRPC.
func (suite *e2eTestSuite) TestMetricsProjectsDependOnlyOnWhatTheyUse() {
	basic, _ := suite.metricsProjects()

	res := suite.goTool(basic, "list", "-deps", "./...")
	suite.Require().Zero(res.code, res.out)
	suite.Contains(res.out, shipwaveModule+"/pkg/metricx")
	suite.NotContains(res.out, shipwaveModule+"/pkg/tracex")
	suite.NotContains(res.out, shipwaveModule+"/pkg/metricx/metricxgrpc")
	suite.NotContains(res.out, "google.golang.org/grpc\n")
}

// A project created without --with-metrics has no metrics code.
func (suite *e2eTestSuite) TestProjectsWithoutMetricsDoNotDependOnThem() {
	basic, _ := suite.tracingProjects()
	for _, dir := range []string{suite.basic, suite.auth, suite.grpcBasic, suite.grpcAuth, basic} {
		res := suite.goTool(dir, "list", "-deps", "./...")
		suite.Require().Zero(res.code, res.out)
		suite.NotContains(res.out, shipwaveModule+"/pkg/metricx", dir)
		suite.NotContains(res.out, "go.opentelemetry.io/otel/sdk/metric", dir)
	}
}

// TestMetricsLive runs the basic metrics project against a real Prometheus,
// which receives OTLP: the requests reach it, by route and status code, the
// probes do not, and the runtime metrics and the pool of the database, a
// real PostgreSQL, come along.
func (suite *e2eTestSuite) TestMetricsLive() {
	testcontainers.SkipIfProviderIsNotHealthy(suite.T())
	basic, _ := suite.metricsProjects()
	prometheus := suite.prometheus()
	ctx := context.Background()
	pg, err := postgres.Run(ctx, "postgres:16-alpine",
		postgres.WithDatabase("oshop"), postgres.WithUsername("postgres"), postgres.WithPassword("password"),
		postgres.BasicWaitStrategies())
	testcontainers.CleanupContainer(suite.T(), pg)
	suite.Require().NoError(err)
	dbHost, err := pg.Host(ctx)
	suite.Require().NoError(err)
	dbPort, err := pg.MappedPort(ctx, "5432/tcp")
	suite.Require().NoError(err)

	binary := filepath.Join(suite.T().TempDir(), "oshop")
	res := suite.goTool(basic, "build", "-o", binary, "./cmd")
	suite.Require().Zero(res.code, res.out)

	port := freePort(suite)
	var logs syncBuffer
	app := exec.Command(binary)
	app.Dir = basic // the app reads its .env; the variables below win over it
	app.Env = append(suite.env(),
		"DATABASE_TYPE=postgres",
		"DATABASE_HOST="+dbHost,
		"DATABASE_PORT="+dbPort.Port(),
		"DATABASE_NAME=oshop",
		"CACHE=", // no Redis of the machine
		"HTTP_SERVER_PORT="+port,
		"LOG_FORMAT=json",
		"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT="+prometheus+"/api/v1/otlp/v1/metrics",
		"OTEL_SERVICE_NAME=oshop-e2e",
		"OTEL_METRIC_EXPORT_INTERVAL=60000", // the shutdown exports them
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

	base := "http://127.0.0.1:" + port
	suite.Require().Eventually(func() bool {
		resp, err := http.Get(base + "/api/v1/welcome")
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}, 30*time.Second, 100*time.Millisecond, "the app does not answer: %s", &logs)
	for _, path := range []string{"/api/v1/welcome", "/api/v1/nowhere", "/livez", "/readyz"} {
		resp, err := http.Get(base + path)
		suite.Require().NoError(err)
		_ = resp.Body.Close()
	}

	suite.Require().NoError(app.Process.Signal(syscall.SIGTERM))
	suite.Require().NoError(app.Wait(), logs.String())
	stopped = true

	out := logs.String()
	suite.Contains(out, `"msg":"metrics on"`, out)
	suite.Contains(out, `"msg":"metrics stopped cleanly"`, out)

	const requests = `http_server_request_duration_seconds_count{job="oshop-e2e"}`
	var series []promSeries
	suite.Require().Eventually(func() bool {
		series = suite.promQuery(prometheus, requests)
		return len(series) > 0
	}, 30*time.Second, 250*time.Millisecond, "the requests did not reach Prometheus: %s", out)
	byRoute := map[string]promSeries{}
	for _, s := range series {
		byRoute[s.Metric["http_route"]+" "+s.Metric["http_response_status_code"]] = s
	}
	suite.Require().Contains(byRoute, "/api/v1/welcome 200", "%v", series)
	suite.Equal("2", byRoute["/api/v1/welcome 200"].Value[1], "the waiting request and the other one")
	suite.Equal("GET", byRoute["/api/v1/welcome 200"].Metric["http_request_method"])
	suite.Contains(byRoute, " 404", "a request without a route has no route label: %v", series)
	suite.Len(series, 2, "the probes are not measured: %v", series)

	suite.NotEmpty(suite.promQuery(prometheus, `go_goroutine_count{job="oshop-e2e"}`), "the runtime")

	// the pool of the database, which the readiness used
	connections := suite.promQuery(prometheus, `db_client_connection_count{job="oshop-e2e",db_client_connection_pool_name="oshop"}`)
	states := map[string]bool{}
	for _, s := range connections {
		states[s.Metric["db_client_connection_state"]] = true
	}
	suite.Equal(map[string]bool{"used": true, "idle": true}, states, "%v", connections)
	maxOpen := suite.promQuery(prometheus, `db_client_connection_max{job="oshop-e2e"}`)
	suite.Require().Len(maxOpen, 1)
	suite.Equal("25", maxOpen[0].Value[1], "DATABASE_MAX_OPEN_CONNS, by default")
	suite.NotEmpty(suite.promQuery(prometheus, `db_client_connection_waits_total{job="oshop-e2e"}`))
}

// prometheus starts a Prometheus container with its OTLP receiver, removed
// at the end of the test, and returns the URL of its API.
func (suite *e2eTestSuite) prometheus() string {
	ctx := context.Background()
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        prometheusImage,
			Cmd:          []string{"--config.file=/etc/prometheus/prometheus.yml", "--web.enable-otlp-receiver"},
			ExposedPorts: []string{"9090/tcp"},
			WaitingFor:   wait.ForHTTP("/-/ready").WithPort("9090/tcp"),
		},
		Started: true,
	})
	testcontainers.CleanupContainer(suite.T(), container)
	suite.Require().NoError(err)

	host, err := container.Host(ctx)
	suite.Require().NoError(err)
	port, err := container.MappedPort(ctx, "9090/tcp")
	suite.Require().NoError(err)
	return "http://" + net.JoinHostPort(host, port.Port())
}

// promSeries is a series of the answer to an instant query: its labels and
// its value, [time, "value"].
type promSeries struct {
	Metric map[string]string `json:"metric"`
	Value  [2]any            `json:"value"`
}

// promQuery runs an instant query, and returns its series: none while
// Prometheus does not have them.
func (suite *e2eTestSuite) promQuery(prometheus, query string) []promSeries {
	resp, err := http.Get(prometheus + "/api/v1/query?query=" + url.QueryEscape(query))
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var body struct {
		Data struct {
			Result []promSeries `json:"result"`
		} `json:"data"`
	}
	suite.Require().NoError(json.NewDecoder(resp.Body).Decode(&body))
	return body.Data.Result
}

// TestMessagingMetricsLive runs a project --with-messaging --with-metrics on
// a real PostgreSQL, against Prometheus: an event waiting in the outbox, the
// broker away, is measured with its age; with the broker back, the relay
// publishes it, and its publishing is measured by event.
func (suite *e2eTestSuite) TestMessagingMetricsLive() {
	testcontainers.SkipIfProviderIsNotHealthy(suite.T())
	dir := filepath.Join(suite.workDir, "omshop")
	res := suite.shipwaveCli(suite.workDir, "new", "omshop", "--with-messaging", "--with-metrics", "--shipwave-path", suite.shipwaveDir)
	suite.Require().Zero(res.code, res.out)
	env := suite.liveServices("omshop")("omshop")
	prometheus := suite.prometheus()
	res = suite.execEnv(dir, env, suite.cli, "migrate", "up")
	suite.Require().Zero(res.code, res.out)
	binary := filepath.Join(suite.T().TempDir(), "omshop")
	res = suite.goTool(dir, "build", "-o", binary, "./cmd")
	suite.Require().Zero(res.code, res.out)

	db := suite.openPostgres(env)
	_, err := db.Exec(`INSERT INTO outbox (id, topic, payload, created_at) VALUES ($1, 'orders.paid', '{}', now() - interval '90 seconds')`, uuid.NewString())
	suite.Require().NoError(err)
	metrics := []string{
		"CACHE=",
		"LOG_FORMAT=json",
		"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT=" + prometheus + "/api/v1/otlp/v1/metrics",
		"OTEL_SERVICE_NAME=omshop-e2e",
		"OTEL_METRIC_EXPORT_INTERVAL=60000", // the shutdown exports them
	}

	// the broker away: the event waits
	logs := suite.runUntilStopped(binary, dir, append(append(env, metrics...), "RABBITMQ_URL="), nil)
	var pending, age []promSeries
	suite.Require().Eventually(func() bool {
		pending = suite.promQuery(prometheus, `messaging_outbox_pending{job="omshop-e2e"}`)
		age = suite.promQuery(prometheus, `messaging_outbox_oldest_age_seconds{job="omshop-e2e"}`)
		return len(pending) > 0 && len(age) > 0
	}, 30*time.Second, 250*time.Millisecond, "the outbox did not reach Prometheus: %s", logs)
	suite.Equal("1", pending[0].Value[1])
	waited, err := strconv.ParseFloat(age[0].Value[1].(string), 64)
	suite.Require().NoError(err)
	suite.GreaterOrEqual(waited, 90.0, "seconds")

	// the broker back: the relay publishes it
	logs = suite.runUntilStopped(binary, dir, append(env, metrics...), func() bool {
		var published int
		suite.Require().NoError(db.QueryRow(`SELECT count(*) FROM outbox WHERE published_at IS NOT NULL`).Scan(&published))
		return published == 1
	})
	var sent []promSeries
	suite.Require().Eventually(func() bool {
		sent = suite.promQuery(prometheus, `messaging_client_operation_duration_seconds_count{job="omshop-e2e",messaging_rabbitmq_destination_routing_key="orders.paid"}`)
		return len(sent) > 0
	}, 30*time.Second, 250*time.Millisecond, "the publishing did not reach Prometheus: %s", logs)
	suite.Equal("1", sent[0].Value[1])
	suite.Equal("publish", sent[0].Metric["messaging_operation_name"])
	suite.Empty(sent[0].Metric["error_type"])
	suite.Equal("0", suite.promQuery(prometheus, `messaging_outbox_pending{job="omshop-e2e"}`)[0].Value[1], "none waits now")
}

// runUntilStopped runs the app's binary in dir with env until it answers
// and done tells it is (nil: at once), then stops it with SIGTERM.
func (suite *e2eTestSuite) runUntilStopped(binary, dir string, env []string, done func() bool) string {
	port := freePort(suite)
	var logs syncBuffer
	app := exec.Command(binary)
	app.Dir = dir // the app reads its .env; the variables below win over it
	app.Env = append(append(suite.env(), env...), "HTTP_SERVER_PORT="+port)
	app.Stdout, app.Stderr = &logs, &logs
	suite.Require().NoError(app.Start())
	stopped := false
	defer func() {
		if !stopped {
			_ = app.Process.Kill()
			_ = app.Wait()
		}
	}()

	suite.Require().Eventually(func() bool {
		resp, err := http.Get("http://127.0.0.1:" + port + "/livez")
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}, 30*time.Second, 100*time.Millisecond, "the app does not answer: %s", &logs)
	if done != nil {
		suite.Require().Eventually(done, 30*time.Second, 100*time.Millisecond, "%s", &logs)
	}

	suite.Require().NoError(app.Process.Signal(syscall.SIGTERM))
	suite.Require().NoError(app.Wait(), logs.String())
	stopped = true
	suite.Contains(logs.String(), `"msg":"metrics stopped cleanly"`, logs.String())
	suite.NotContains(logs.String(), `"msg":"opentelemetry failed"`, "the last export still reads the outbox: %s", logs.String())
	return logs.String()
}

// openPostgres opens the database of env (liveServices), until the test
// ends.
func (suite *e2eTestSuite) openPostgres(env []string) *sql.DB {
	settings := map[string]string{}
	for _, kv := range env {
		key, value, _ := strings.Cut(kv, "=")
		settings[key] = value
	}
	db, err := sql.Open("pgx", fmt.Sprintf("postgres://postgres:password@%s/%s?sslmode=disable",
		net.JoinHostPort(settings["DATABASE_HOST"], settings["DATABASE_PORT"]), settings["DATABASE_NAME"]))
	suite.Require().NoError(err)
	suite.T().Cleanup(func() { _ = db.Close() })
	return db
}
