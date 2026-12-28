//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// jaegerImage is the image of the docker-compose.yml of the projects
// created --with-tracing.
const jaegerImage = "jaegertracing/jaeger:2.23.0"

// tracingProjects creates, once, the projects with --with-tracing: basic,
// and with auth, gRPC and the gin router.
func (suite *e2eTestSuite) tracingProjects() (basic, auth string) {
	basic = filepath.Join(suite.workDir, "tshop")
	auth = filepath.Join(suite.workDir, "tstore")
	if _, err := os.Stat(basic); err == nil {
		return basic, auth
	}

	res := suite.shipwaveCli(suite.workDir, "new", "tshop", "--with-tracing", "--shipwave-path", suite.shipwaveDir)
	suite.Require().Zero(res.code, res.out)
	res = suite.shipwaveCli(suite.workDir, "new", "github.com/acme/tstore", "--with-auth", "--with-grpc", "--with-tracing",
		"--router", "gin", "--shipwave-path", suite.shipwaveDir)
	suite.Require().DirExists(auth, res.out)
	suite.Contains(res.out, "the auth migrations could not be applied", "nothing listens on the database port")
	return basic, auth
}

func (suite *e2eTestSuite) TestTracingProjects() {
	basic, auth := suite.tracingProjects()

	for _, dir := range []string{basic, auth} {
		suite.FileExists(filepath.Join(dir, "internal/framework/engine/tracing.go"))
		suite.assertProjectWorks(dir)
	}
}

// A project created without --with-tracing has no tracing code: not even the
// dependency.
func (suite *e2eTestSuite) TestProjectsWithoutTracingDoNotDependOnIt() {
	for _, dir := range []string{suite.basic, suite.auth, suite.grpcBasic, suite.grpcAuth} {
		res := suite.goTool(dir, "list", "-deps", "./...")
		suite.Require().Zero(res.code, res.out)
		suite.NotContains(res.out, "go.opentelemetry.io/", dir)
		suite.NotContains(res.out, shipwaveModule+"/pkg/tracex", dir)
	}
}

// TestTracingLive runs the basic tracing project against a real Jaeger: a
// request that comes with a traceparent is a span of the caller's trace,
// named after its route, the logs of the request carry the trace id, and the
// span reaches Jaeger when the app stops.
func (suite *e2eTestSuite) TestTracingLive() {
	testcontainers.SkipIfProviderIsNotHealthy(suite.T())
	basic, _ := suite.tracingProjects()
	otlp, query := suite.jaeger()

	binary := filepath.Join(suite.T().TempDir(), "tshop")
	res := suite.goTool(basic, "build", "-o", binary, "./cmd")
	suite.Require().Zero(res.code, res.out)

	port := freePort(suite)
	var logs syncBuffer
	app := exec.Command(binary)
	app.Dir = basic // the app reads its .env; the variables below win over it
	app.Env = append(suite.env(),
		"DATABASE_TYPE=",
		"HTTP_SERVER_PORT="+port,
		"LOG_FORMAT=json",
		"OTEL_EXPORTER_OTLP_ENDPOINT="+otlp,
		"OTEL_SERVICE_NAME=tshop-e2e",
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

	const traceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	url := "http://127.0.0.1:" + port + "/api/v1/welcome"
	var status int
	suite.Require().Eventually(func() bool {
		req, err := http.NewRequest(http.MethodGet, url, nil)
		suite.Require().NoError(err)
		req.Header.Set("traceparent", "00-"+traceID+"-00f067aa0ba902b7-01")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		status = resp.StatusCode
		return true
	}, 30*time.Second, 100*time.Millisecond, "the app does not answer: %s", &logs)
	suite.Require().Equal(http.StatusOK, status, logs.String())

	suite.Require().NoError(app.Process.Signal(syscall.SIGTERM))
	suite.Require().NoError(app.Wait(), logs.String())
	stopped = true

	out := logs.String()
	suite.Contains(out, `"msg":"tracing on"`, out)
	suite.Contains(out, `"msg":"tracing stopped cleanly"`, out)
	suite.Contains(out, `"trace_id":"`+traceID+`"`, "the request log carries the caller's trace: %s", out)

	// Jaeger indexes the spans it receives a moment later
	var trace jaegerTrace
	suite.Require().Eventually(func() bool {
		trace = suite.jaegerTrace(query, traceID)
		return len(trace.Spans) > 0
	}, 30*time.Second, 250*time.Millisecond, "the span did not reach Jaeger")
	suite.Require().Len(trace.Spans, 1, "one span per request")
	span := trace.Spans[0]
	suite.Equal("GET /api/v1/welcome", span.OperationName)
	suite.Equal("tshop-e2e", trace.Processes[span.ProcessID].ServiceName)
	suite.Require().NotEmpty(span.References, "a child of the caller's span")
	suite.Equal("00f067aa0ba902b7", span.References[0].SpanID)
	tags := map[string]any{}
	for _, tag := range span.Tags {
		tags[tag.Key] = tag.Value
	}
	suite.Equal("/api/v1/welcome", tags["http.route"])
	suite.Equal("server", tags["span.kind"])
	suite.NotEmpty(tags["request_id"])
}

// jaeger starts a Jaeger container, removed at the end of the test, and
// returns the URL of its OTLP gRPC receiver and of its query API.
func (suite *e2eTestSuite) jaeger() (otlp, query string) {
	ctx := context.Background()
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        jaegerImage,
			ExposedPorts: []string{"4317/tcp", "16686/tcp"},
			WaitingFor: wait.ForAll(
				wait.ForListeningPort("4317/tcp"),
				wait.ForHTTP("/").WithPort("16686/tcp"),
			),
		},
		Started: true,
	})
	testcontainers.CleanupContainer(suite.T(), container)
	suite.Require().NoError(err)

	host, err := container.Host(ctx)
	suite.Require().NoError(err)
	grpcPort, err := container.MappedPort(ctx, "4317/tcp")
	suite.Require().NoError(err)
	queryPort, err := container.MappedPort(ctx, "16686/tcp")
	suite.Require().NoError(err)
	return "http://" + net.JoinHostPort(host, grpcPort.Port()), "http://" + net.JoinHostPort(host, queryPort.Port())
}

type jaegerTrace struct {
	Spans []struct {
		SpanID        string `json:"spanID"`
		OperationName string `json:"operationName"`
		ProcessID     string `json:"processID"`
		References    []struct {
			SpanID string `json:"spanID"`
		} `json:"references"`
		Tags []struct {
			Key   string `json:"key"`
			Value any    `json:"value"`
		} `json:"tags"`
	} `json:"spans"`
	Processes map[string]struct {
		ServiceName string `json:"serviceName"`
	} `json:"processes"`
}

// jaegerTrace returns the trace of the query API, empty while Jaeger does not
// have it.
func (suite *e2eTestSuite) jaegerTrace(query, traceID string) jaegerTrace {
	resp, err := http.Get(query + "/api/traces/" + traceID)
	if err != nil {
		return jaegerTrace{}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return jaegerTrace{}
	}
	var body struct {
		Data []jaegerTrace `json:"data"`
	}
	suite.Require().NoError(json.NewDecoder(resp.Body).Decode(&body))
	if len(body.Data) == 0 {
		return jaegerTrace{}
	}
	return body.Data[0]
}

func freePort(suite *e2eTestSuite) string {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	suite.Require().NoError(err)
	defer listener.Close()
	return fmt.Sprint(listener.Addr().(*net.TCPAddr).Port)
}

// syncBuffer is the output of the app, written by its process while the test
// reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
