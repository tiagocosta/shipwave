package app

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gertd/go-pluralize"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/cli/templates"
)

type shipwaveCliTestSuite struct {
	suite.Suite
}

func TestShipwaveCliTestSuite(t *testing.T) {
	suite.Run(t, new(shipwaveCliTestSuite))
}

func (suite *shipwaveCliTestSuite) SetupTest() {
	isolateEnv(suite.T())
}

func (suite *shipwaveCliTestSuite) TestNewShipwaveCli() {
	wd, err := os.Getwd()
	suite.Require().NoError(err)

	cli := NewShipwaveCli()

	suite.Equal(wd, cli.RootPath)
	suite.Equal(buildVersion(), cli.Version, "the version Go stamps into the binary")
	suite.NotNil(cli.plur)
	suite.Nil(cli.config, "config is only loaded on demand")
}

func (suite *shipwaveCliTestSuite) TestGetters() {
	cli := newTestCli(suite.T(), "github.com/acme/shop", "postgres")

	suite.Equal("github.com/acme/shop", cli.GetAppName())
	suite.Equal("postgres", cli.GetDBType())
}

func (suite *shipwaveCliTestSuite) TestGettersWithoutConfig() {
	cli := &ShipwaveCli{}

	suite.NotPanics(func() {
		suite.Empty(cli.GetAppName())
		suite.Empty(cli.GetDBType())
	})
}

func (suite *shipwaveCliTestSuite) TestNewApp() {
	goLog := fakeGo(suite.T())
	parent := suite.T().TempDir()
	cli := &ShipwaveCli{RootPath: parent, Version: DevelVersion}

	suite.Require().NoError(cli.NewApp("github.com/acme/shop", "shop"))

	root := filepath.Join(parent, "shop")
	suite.Equal(root, cli.RootPath)

	for _, folder := range Folders {
		suite.DirExists(filepath.Join(root, folder))
	}

	suite.ElementsMatch([]string{
		".env",
		".gitignore",
		".dockerignore",
		".github/workflows/ci.yml",
		"deploy/k8s/kustomization.yaml",
		"deploy/k8s/deployment.yaml",
		"deploy/k8s/service.yaml",
		"deploy/k8s/pdb.yaml",
		"deploy/k8s/config.env",
		"deploy/k8s/secrets.env.example",
		"deploy/k8s/migrate/kustomization.yaml",
		"deploy/k8s/migrate/job.yaml",
		"deploy/k8s/migrate/secrets.env.example",
		"loadtest/compose.yaml",
		"loadtest/load.env",
		"loadtest/k6/lib.js",
		"loadtest/k6/smoke.js",
		"loadtest/k6/custom.js.example",
		"Dockerfile",
		"Dockerfile.migrate",
		"docker-compose.yml",
		"Makefile",
		"go.mod",
		"cmd/main.go",
		"internal/domain/err.go",
		"internal/domain/err_test.go",
		"internal/framework/http/middlewares/err.go",
		"internal/framework/http/handlers/welcome.go",
		"internal/framework/http/handlers/request.go",
		"internal/framework/http/handlers/response.go",
		"internal/framework/http/handlers/response_test.go",
		"internal/framework/http/handlers/health_check.go",
		"internal/framework/http/handlers/health_check_test.go",
		"internal/framework/http/routes/router.go",
		"internal/framework/http/routes/router_test.go",
		"internal/framework/http/routes/routes.go",
		"internal/framework/engine/engine.go",
		"internal/framework/engine/engine_test.go",
		"internal/framework/config/config.go",
		"internal/framework/config/config_test.go",
		"internal/framework/config/http_clients.go",
		"internal/framework/config/http_clients_test.go",
		"internal/framework/server/http.go",
		"internal/framework/server/http_test.go",
	}, projectFiles(suite.T(), root))
	for _, folder := range GrpcFolders {
		suite.NoDirExists(filepath.Join(root, folder), "no gRPC without --with-grpc")
	}
	suite.Contains(readFile(suite.T(), root, ".env"), "\nDATABASE_MAX_OPEN_CONNS=25\nDATABASE_MAX_IDLE_CONNS=25\n"+
		"DATABASE_CONN_MAX_LIFETIME=30m\nDATABASE_CONN_MAX_IDLE_TIME=1m\n", "a limit of connections")
	suite.Contains(readFile(suite.T(), root, "internal/framework/engine/engine.go"),
		"database.OpenDB(cfg.Database.Settings, cfg.Database.QueryType)", "with the pool of .env")
	// the probes, with or without the auth
	suite.Contains(readFile(suite.T(), root, "internal/framework/http/routes/routes.go"), `probes.GET("/livez", handlers.Health.Liveness)`)
	suite.Contains(readFile(suite.T(), root, "internal/framework/http/routes/routes.go"), `probes.GET("/readyz", handlers.Health.Readiness)`)
	suite.Contains(readFile(suite.T(), root, "internal/framework/engine/engine.go"), "handlers.NewHealthHandler(app.healthChecks()...)")
	suite.Contains(readFile(suite.T(), root, "internal/framework/engine/engine.go"), `{Name: "database", Service: pinger(app.DB), Required: true}`)
	suite.Contains(readFile(suite.T(), root, "cmd/main.go"), "app.Drain()", "out of the load balancer before the shutdown")
	suite.Contains(readFile(suite.T(), root, ".env"), "\nAPP_SHUTDOWN_DELAY=0s\n")
	suite.NotContains(readFile(suite.T(), root, ".env"), "GRPC_", "no gRPC without --with-grpc")
	suite.NotContains(readFile(suite.T(), root, "Makefile"), "proto", "no gRPC without --with-grpc")
	assertNoGrpcImports(suite.T(), root)
	for _, folder := range MessagingFolders {
		suite.NoDirExists(filepath.Join(root, folder), "no messaging without --with-messaging")
	}
	suite.NotContains(readFile(suite.T(), root, ".env"), "RABBITMQ_", "no messaging without --with-messaging")
	suite.NotContains(readFile(suite.T(), root, "docker-compose.yml"), "rabbitmq", "no messaging without --with-messaging")
	assertNoMessagingImports(suite.T(), root)
	suite.NotContains(readFile(suite.T(), root, ".env"), "OTEL_", "no tracing without --with-tracing")
	suite.NotContains(readFile(suite.T(), root, "docker-compose.yml"), "jaeger", "no tracing without --with-tracing")
	assertNoTelemetryImports(suite.T(), root)

	suite.Contains(readFile(suite.T(), root, ".env"), "\nAPP_NAME=github.com/acme/shop\n")
	suite.Contains(readFile(suite.T(), root, "Makefile"), "BINARY_NAME=shopApp")
	suite.Equal("github.com/acme/shop", cli.GetAppName(), "config must come from the generated .env")
	suite.Contains(readFile(suite.T(), root, "cmd/main.go"), `"github.com/acme/shop/internal/framework/engine"`)
	suite.Contains(readFile(suite.T(), root, "internal/framework/http/routes/router.go"), "http.NewServeMux()", "std is the default router")
	assertGoFilesParse(suite.T(), root)

	// both commands finished, in order: tidy only succeeds after init wrote go.mod
	suite.Equal([]string{"mod init github.com/acme/shop", "mod tidy"}, goCalls(suite.T(), goLog))
}

func (suite *shipwaveCliTestSuite) TestNewAppWithGRPC() {
	fakeGo(suite.T())
	parent := suite.T().TempDir()
	cli := &ShipwaveCli{RootPath: parent}

	suite.Require().NoError(cli.NewApp("github.com/acme/shop", "shop", WithGRPC()))

	root := cli.RootPath
	for _, folder := range GrpcFolders {
		suite.DirExists(filepath.Join(root, folder))
	}
	files := projectFiles(suite.T(), root)
	for _, file := range []string{
		"internal/framework/config/grpc_clients.go",
		"internal/framework/config/grpc_clients_test.go",
		"internal/framework/server/grpc.go",
		"internal/framework/server/grpc_test.go",
		"internal/framework/grpc/servers/errors.go",
		"internal/framework/grpc/servers/errors_test.go",
	} {
		suite.Contains(files, file)
	}
	suite.Contains(readFile(suite.T(), root, ".env"), "\nGRPC_SERVER_PORT=\n")
	suite.Contains(readFile(suite.T(), root, ".env"), "\nGRPC_CLIENT_SERVICES=\n")
	suite.Contains(readFile(suite.T(), root, "Makefile"), "\nMODULE=github.com/acme/shop\n")
	suite.Contains(readFile(suite.T(), root, "Makefile"), "\nproto:\n")
	suite.Contains(readFile(suite.T(), root, "cmd/main.go"), "app.GRPC.Serve()")
	suite.Contains(readFile(suite.T(), root, "internal/framework/engine/engine.go"), "func (app *App) registerGrpcServices()")
	suite.Contains(readFile(suite.T(), root, "internal/framework/engine/engine.go"), "func (app *App) dialGrpc(")
	suite.Contains(readFile(suite.T(), root, "internal/framework/config/config.go"), "GRPCClients []GRPCClient")
	suite.NotContains(readFile(suite.T(), root, "internal/framework/server/grpc.go"), "grpcauth", "no auth without --with-auth")
	assertGoFilesParse(suite.T(), root)
}

func (suite *shipwaveCliTestSuite) TestNewAppWithMessaging() {
	fakeGo(suite.T())
	parent := suite.T().TempDir()
	cli := &ShipwaveCli{RootPath: parent}

	suite.Require().NoError(cli.NewApp("github.com/acme/shop", "shop", WithMessaging()))

	root := cli.RootPath
	for _, folder := range MessagingFolders {
		suite.DirExists(filepath.Join(root, folder))
	}
	files := projectFiles(suite.T(), root)
	for _, file := range []string{
		"internal/domain/event.go",
		"internal/domain/transactor.go",
		"internal/framework/database/db.go",
		"internal/framework/database/db_test.go",
		"internal/framework/models/outbox.go",
		"internal/framework/models/inbox.go",
		"internal/framework/repository/gorm/transactor.go",
		"internal/framework/repository/gorm/outbox_repository.go",
		"internal/framework/repository/gorm/outbox_repository_test.go",
		"internal/framework/repository/gorm/inbox_repository.go",
		"internal/framework/repository/gorm/inbox_repository_test.go",
		"internal/framework/repository/gorm/dryrun_test.go",
		"internal/framework/repository/gorm/database_test.go",
		"internal/framework/messaging/relay.go",
		"internal/framework/messaging/relay_test.go",
		"internal/framework/messaging/consumers.go",
		"internal/framework/messaging/consumers_test.go",
		"internal/framework/messaging/messages.go",
		"internal/framework/messaging/messages_test.go",
		"internal/framework/messaging/topology.go",
	} {
		suite.Contains(files, file)
	}
	var migrations []string
	for _, file := range files {
		if strings.HasPrefix(file, "migrations/") {
			migrations = append(migrations, file)
		}
	}
	suite.Require().Len(migrations, 2, "the migration of the outbox and the inbox, up and down")
	suite.True(strings.HasSuffix(migrations[0], "_create_messaging_tables.down.sql"))
	suite.True(strings.HasSuffix(migrations[1], "_create_messaging_tables.up.sql"))
	up := readFile(suite.T(), root, migrations[1])
	suite.Contains(up, "payload JSON NOT NULL", "the postgres migration of the .env's database")
	suite.Contains(up, "CREATE TABLE IF NOT EXISTS inbox")
	suite.NotContains(up, "trace_parent", "no trace without --with-tracing")
	suite.Equal("DROP TABLE IF EXISTS inbox;\nDROP TABLE IF EXISTS outbox;\n", readFile(suite.T(), root, migrations[0]))

	suite.Contains(readFile(suite.T(), root, ".env"), "\nRABBITMQ_URL=amqp://guest:guest@localhost:5672/\n")
	suite.Contains(readFile(suite.T(), root, "docker-compose.yml"), "image: 'rabbitmq:4-management-alpine'")
	suite.Contains(readFile(suite.T(), root, ".env"), "\nRABBITMQ_CONSUMER_PREFETCH=10\n")
	suite.Contains(readFile(suite.T(), root, "cmd/main.go"), "go app.Relay.Start(ctx)")
	suite.Contains(readFile(suite.T(), root, "cmd/main.go"), "serverErr <- app.Consumers.Serve()")
	suite.Contains(readFile(suite.T(), root, "internal/framework/engine/engine.go"), "func (app *App) initMessaging() error")
	suite.Contains(readFile(suite.T(), root, "internal/framework/engine/engine.go"), "func (app *App) registerConsumers() {")
	suite.Contains(readFile(suite.T(), root, "internal/framework/engine/engine.go"), "wg.Go(func() { app.Consumers.Shutdown(ctx) })")
	suite.Contains(readFile(suite.T(), root, "internal/framework/config/config.go"), "readRabbitMQ(r)")
	suite.Contains(readFile(suite.T(), root, "internal/framework/database/db.go"), "Logger: gormlog.New(nil, slowQueryThreshold)",
		"GORM logs the slow queries, without their values")
	suite.Contains(readFile(suite.T(), root, "internal/framework/messaging/topology.go"), `const AppID = "shop"`)
	suite.NotContains(files, "internal/framework/messaging/metrics.go", "no metrics without --with-metrics")
	suite.Contains(readFile(suite.T(), root, "internal/framework/repository/gorm/outbox_repository.go"), "}\n\n// DeletePublishedBefore",
		"no PendingStats, and the blank line kept")
	assertNoGrpcImports(suite.T(), root)
	assertNoTelemetryImports(suite.T(), root)
	assertGoFilesParse(suite.T(), root)
}

func (suite *shipwaveCliTestSuite) TestNewAppWithTracing() {
	fakeGo(suite.T())
	parent := suite.T().TempDir()
	cli := &ShipwaveCli{RootPath: parent}

	suite.Require().NoError(cli.NewApp("github.com/acme/shop", "shop", WithTracing()))

	root := cli.RootPath
	files := projectFiles(suite.T(), root)
	suite.Contains(files, "internal/framework/engine/tracing.go")
	suite.Contains(files, "internal/framework/engine/tracing_test.go")
	env := readFile(suite.T(), root, ".env")
	suite.Contains(env, "\nOTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4317\n")
	suite.Contains(env, "\nOTEL_SERVICE_NAME=shop\n")
	suite.Contains(env, "\nOTEL_TRACES_SAMPLER=parentbased_traceidratio\n")
	suite.Contains(readFile(suite.T(), root, "docker-compose.yml"), "jaegertracing/jaeger:2.23.0")
	suite.Contains(readFile(suite.T(), root, "cmd/main.go"), "tracex.SetGlobals(app.Tracing, app.Logger)")
	suite.Contains(readFile(suite.T(), root, "internal/framework/engine/engine.go"), "app.initTracing()")
	suite.Contains(readFile(suite.T(), root, "internal/framework/engine/engine.go"), "app.closeTracing()")
	suite.Contains(readFile(suite.T(), root, "internal/framework/engine/engine.go"), "tracex.HTTPClient(app.Tracing, name)")
	suite.Contains(readFile(suite.T(), root, "internal/framework/config/config.go"), "readTracing(r)")
	suite.Contains(readFile(suite.T(), root, "internal/framework/server/http.go"), "tracex.HTTP(tracing)")
	suite.Contains(readFile(suite.T(), root, "internal/framework/http/routes/router.go"), "tracex.SetRoute")
	suite.Contains(readFile(suite.T(), root, "internal/framework/engine/tracing_test.go"), "Test_GivenTheProbes_WhenServed_ThenTheyAreNotTraced", "the probes, without the auth too")
	for _, folder := range GrpcFolders {
		suite.NoDirExists(filepath.Join(root, folder), "the OTLP exporter speaks gRPC, but the project serves none")
	}
	assertNoMessagingImports(suite.T(), root)
	assertGoFilesParse(suite.T(), root)
}

// With gRPC and messaging, the calls, the queries, the Redis commands and the
// messages are traced too.
func (suite *shipwaveCliTestSuite) TestNewAppWithTracingTracesGRPCAndTheDatabase() {
	fakeGo(suite.T())
	parent := suite.T().TempDir()
	cli := &ShipwaveCli{RootPath: parent}

	suite.Require().NoError(cli.NewApp("github.com/acme/shop", "shop", WithTracing(), WithGRPC(), WithMessaging()))

	root := cli.RootPath
	grpcServer := readFile(suite.T(), root, "internal/framework/server/grpc.go")
	suite.Contains(grpcServer, "tracex.GRPCServer(tracing)")
	suite.Contains(grpcServer, "grpcx.RequestIDUnary(), tracex.GRPCRequestIDUnary(),", "the request id reaches the span")
	suite.Contains(grpcServer, "grpcx.RequestIDStream(), tracex.GRPCRequestIDStream(),")
	engine := readFile(suite.T(), root, "internal/framework/engine/engine.go")
	suite.Contains(engine, "server.NewGRPC(app.Config.GRPC, app.Logger, app.Tracing)")
	suite.Contains(engine, "tracex.GRPCClient(app.Tracing)")
	suite.Contains(engine, "tracex.Redis(app.Redis, app.Tracing)")
	suite.Contains(engine, "gormdb.NewGormDB(app.DB.DBType, app.DB.Pool, app.Tracing)")
	suite.Contains(readFile(suite.T(), root, "internal/framework/database/db.go"), "tracexgorm.Plugin(tracing)")
	tracingTest := readFile(suite.T(), root, "internal/framework/engine/tracing_test.go")
	suite.Contains(tracingTest, "Test_GivenAGrpcCallInARequest_WhenServed_ThenTheClientAndTheServerSpansAreOfItsTrace")
	suite.Contains(readFile(suite.T(), root, "internal/framework/server/grpc_test.go"), "Test_GivenACall_WhenServed_ThenItRunsInASpanThatItsLogsPointTo")

	// the trace of a request goes on through the outbox to the consumers
	var up string
	for _, file := range projectFiles(suite.T(), root) {
		if strings.HasSuffix(file, "_create_messaging_tables.up.sql") {
			up = readFile(suite.T(), root, file)
		}
	}
	suite.Contains(up, "trace_parent VARCHAR(55) NOT NULL DEFAULT ''")
	suite.Contains(readFile(suite.T(), root, "internal/framework/models/outbox.go"), "TraceParent string")
	suite.Contains(readFile(suite.T(), root, "internal/framework/repository/gorm/outbox_repository.go"), "tracex.TraceParent(ctx)")
	suite.Contains(readFile(suite.T(), root, "internal/framework/messaging/relay.go"), "tracex.StartPublish(ctx, r.settings.Tracing, m.TraceParent,")
	suite.Contains(readFile(suite.T(), root, "internal/framework/messaging/consumers.go"), "tracex.StartProcess(ctx, s.settings.Tracing,")
	suite.Equal(2, strings.Count(engine, "Tracing:   app.Tracing,"), "the relay and the consumers")
	assertGoFilesParse(suite.T(), root)
}

// A project created by an earlier command uses tracing when it has the
// tracing file of the engine.
func (suite *shipwaveCliTestSuite) TestUsesTracingFromTheProjectFiles() {
	for _, uses := range []bool{false, true} {
		cli := &ShipwaveCli{RootPath: suite.T().TempDir()}
		if uses {
			suite.Require().NoError(os.MkdirAll(filepath.Join(cli.RootPath, "internal/framework/engine"), 0o755))
			suite.Require().NoError(os.WriteFile(filepath.Join(cli.RootPath, tracingFile), nil, 0o644))
		}

		suite.Equal(uses, cli.usesTracing())
		suite.Require().NotNil(cli.tracing, "it looks once")
		suite.Equal(uses, *cli.tracing)
	}
}

// WithAuth run by a later command keeps the tracing of the project, and
// rewrites its test for the routes of the auth.
func (suite *shipwaveCliTestSuite) TestWithAuthKeepsTheTracingOfTheProject() {
	suite.T().Setenv("DATABASE_HOST", "127.0.0.1")
	suite.T().Setenv("DATABASE_PORT", "1")
	for _, tracing := range []bool{false, true} {
		var opts []NewAppOption
		if tracing {
			opts = append(opts, WithTracing())
		}
		cli := suite.newProject(opts...)

		suite.ErrorIs(cli.WithAuth(), ErrAuthMigrations, "tracing=%v", tracing)

		engine := readFile(suite.T(), cli.RootPath, "internal/framework/engine/engine.go")
		suite.Contains(engine, "type AuthUsecases struct", "tracing=%v", tracing)
		suite.Equal(tracing, strings.Contains(engine, "app.initTracing()"), "tracing=%v", tracing)
		suite.Equal(tracing, strings.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/config/config.go"), "readTracing(r)"), "tracing=%v", tracing)
		suite.Equal(tracing, strings.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/server/http.go"), "tracex.HTTP(tracing)"), "tracing=%v", tracing)
		suite.Equal(tracing, strings.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/http/routes/router.go"), "tracex.SetRoute"), "tracing=%v", tracing)
		suite.Equal(tracing, strings.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/database/db.go"), "tracexgorm.Plugin(tracing)"), "tracing=%v", tracing)
		suite.Equal(tracing, strings.Contains(engine, "gormdb.NewGormDB(app.DB.DBType, app.DB.Pool, app.Tracing)"), "tracing=%v", tracing)
		if tracing {
			suite.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/engine/tracing_test.go"), `"GET /api/v1/users/me"`, "the test traces a route of the auth")
			suite.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/engine/tracing_test.go"), "Test_GivenTheProbes_WhenServed_ThenTheyAreNotTraced")
			suite.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/repository/gorm/database_test.go"), "noop.NewTracerProvider()")
		} else {
			suite.NoFileExists(filepath.Join(cli.RootPath, tracingFile))
			assertNoTelemetryImports(suite.T(), cli.RootPath)
		}
		assertGoFilesParse(suite.T(), cli.RootPath)
	}
}

func (suite *shipwaveCliTestSuite) TestNewAppWithMetrics() {
	fakeGo(suite.T())
	parent := suite.T().TempDir()
	cli := &ShipwaveCli{RootPath: parent}

	suite.Require().NoError(cli.NewApp("github.com/acme/shop", "shop", WithMetrics()))

	root := cli.RootPath
	files := projectFiles(suite.T(), root)
	suite.Contains(files, metricsFile)
	suite.Contains(files, "internal/framework/engine/metrics_test.go")
	suite.NotContains(files, tracingFile, "the metrics need no tracing")
	env := readFile(suite.T(), root, ".env")
	suite.Contains(env, "\nOTEL_SERVICE_NAME=shop\n")
	suite.Contains(env, "\nOTEL_EXPORTER_OTLP_METRICS_ENDPOINT=http://localhost:9090/api/v1/otlp/v1/metrics\n")
	suite.Contains(env, "\nOTEL_METRIC_EXPORT_INTERVAL=15000\n")
	suite.NotContains(env, "OTEL_EXPORTER_OTLP_ENDPOINT=", "no traces")
	compose := readFile(suite.T(), root, "docker-compose.yml")
	suite.Contains(compose, "prom/prometheus:v3.17.0")
	suite.Contains(compose, "--web.enable-otlp-receiver")
	suite.NotContains(compose, "jaegertracing")
	suite.Contains(readFile(suite.T(), root, "cmd/main.go"), "metricx.SetGlobals(app.Metrics, app.Logger)")
	engine := readFile(suite.T(), root, "internal/framework/engine/engine.go")
	suite.Contains(engine, "app.initMetrics()")
	suite.Contains(engine, "app.closeMetrics()")
	suite.Contains(engine, "metricx.DBPool(app.Metrics, cfg.Database.Settings.Name, db.Pool)")
	suite.Contains(engine, "metricx.Redis(app.Redis, app.Metrics)")
	suite.Contains(engine, "metricx.HTTPClient(app.Metrics, name)")
	suite.NotContains(engine, "rateLimiter(", "no rate limit without the auth")
	suite.Contains(readFile(suite.T(), root, "internal/framework/config/config.go"), "readMetrics(r)")
	suite.Contains(readFile(suite.T(), root, "internal/framework/server/http.go"), "httpmw.RequestID(), metricx.HTTP(metrics), httpmw.Logger(log, cfg.LogRequests)")
	router := readFile(suite.T(), root, "internal/framework/http/routes/router.go")
	suite.Contains(router, "metricx.SetRoute(req, route)")
	suite.NotContains(router, "tracex.")
	suite.Contains(readFile(suite.T(), root, "internal/framework/engine/metrics_test.go"), `"/api/v1/welcome"`)
	for _, folder := range GrpcFolders {
		suite.NoDirExists(filepath.Join(root, folder))
	}
	assertNoGrpcImports(suite.T(), root)
	assertNoMessagingImports(suite.T(), root)
	assertGoFilesParse(suite.T(), root)
}

// With gRPC and tracing, the calls are measured too, and the measures come
// before the spans, so the calls run in the span of the tracing.
func (suite *shipwaveCliTestSuite) TestNewAppWithMetricsMeasuresGRPCBeforeTheSpans() {
	fakeGo(suite.T())
	parent := suite.T().TempDir()
	cli := &ShipwaveCli{RootPath: parent}

	suite.Require().NoError(cli.NewApp("github.com/acme/shop", "shop", WithMetrics(), WithTracing(), WithGRPC()))

	root := cli.RootPath
	suite.Contains(readFile(suite.T(), root, "internal/framework/server/grpc.go"), "metricxgrpc.Server(metrics),\n\t\ttracex.GRPCServer(tracing),")
	engine := readFile(suite.T(), root, "internal/framework/engine/engine.go")
	suite.Contains(engine, "server.NewGRPC(app.Config.GRPC, app.Logger, app.Tracing, app.Metrics)")
	suite.Contains(engine, "metricx.HTTPClient(app.Metrics, name)),\n\t\thttpclient.WithTransport(tracex.HTTPClient(app.Tracing, name)),")
	suite.Contains(engine, "telemetry := []grpc.DialOption{metricxgrpc.Client(app.Metrics), tracex.GRPCClient(app.Tracing)}")
	suite.Contains(readFile(suite.T(), root, "internal/framework/server/http.go"), "metricx.HTTP(metrics), tracex.HTTP(tracing),")
	router := readFile(suite.T(), root, "internal/framework/http/routes/router.go")
	suite.Contains(router, "tracex.SetRoute(req, route)\n\tmetricx.SetRoute(req, route)")
	suite.Contains(readFile(suite.T(), root, "internal/framework/server/grpc_test.go"), "Test_GivenAHealthCheck_WhenServed_ThenItIsNotMeasured")
	assertGoFilesParse(suite.T(), root)
}

// With messaging, the publishing, the processing and the outbox are measured
// too.
func (suite *shipwaveCliTestSuite) TestNewAppWithMetricsMeasuresTheMessaging() {
	fakeGo(suite.T())
	parent := suite.T().TempDir()
	cli := &ShipwaveCli{RootPath: parent}

	suite.Require().NoError(cli.NewApp("github.com/acme/shop", "shop", WithMetrics(), WithMessaging()))

	root := cli.RootPath
	files := projectFiles(suite.T(), root)
	suite.Contains(files, "internal/framework/messaging/metrics.go")
	suite.Contains(files, "internal/framework/messaging/metrics_test.go")
	engine := readFile(suite.T(), root, "internal/framework/engine/engine.go")
	suite.Contains(engine, "messaging.MeasureOutbox(app.Metrics, outbox)")
	suite.Equal(2, strings.Count(engine, "Metrics:   app.Metrics,"), "the relay and the consumers")
	suite.Contains(readFile(suite.T(), root, "internal/framework/messaging/relay.go"), "recordPublish(ctx, r.publishes, start, r.settings.Exchange, m.Topic, err)")
	suite.Contains(readFile(suite.T(), root, "internal/framework/messaging/consumers.go"), "recordProcess(context.WithoutCancel(ctx), s.processes, start, r.queue.Name, measured)")
	outbox := readFile(suite.T(), root, "internal/framework/repository/gorm/outbox_repository.go")
	suite.Contains(outbox, "}\n\n// PendingStats returns")
	suite.Contains(outbox, "}\n\n// DeletePublishedBefore")
	assertGoFilesParse(suite.T(), root)
}

// A project created by an earlier command uses metrics when it has the
// metrics file of the engine.
func (suite *shipwaveCliTestSuite) TestUsesMetricsFromTheProjectFiles() {
	for _, uses := range []bool{false, true} {
		cli := &ShipwaveCli{RootPath: suite.T().TempDir()}
		if uses {
			suite.Require().NoError(os.MkdirAll(filepath.Join(cli.RootPath, "internal/framework/engine"), 0o755))
			suite.Require().NoError(os.WriteFile(filepath.Join(cli.RootPath, metricsFile), nil, 0o644))
		}

		suite.Equal(uses, cli.usesMetrics())
		suite.Require().NotNil(cli.metrics, "it looks once")
		suite.Equal(uses, *cli.metrics)
	}
}

// WithAuth run by a later command keeps the metrics of the project, and
// rewrites its test for the routes of the auth.
func (suite *shipwaveCliTestSuite) TestWithAuthKeepsTheMetricsOfTheProject() {
	suite.T().Setenv("DATABASE_HOST", "127.0.0.1")
	suite.T().Setenv("DATABASE_PORT", "1")
	for _, metrics := range []bool{false, true} {
		var opts []NewAppOption
		if metrics {
			opts = append(opts, WithMetrics())
		}
		cli := suite.newProject(opts...)

		suite.ErrorIs(cli.WithAuth(), ErrAuthMigrations, "metrics=%v", metrics)

		engine := readFile(suite.T(), cli.RootPath, "internal/framework/engine/engine.go")
		suite.Contains(engine, "type AuthUsecases struct", "metrics=%v", metrics)
		suite.Equal(metrics, strings.Contains(engine, "app.initMetrics()"), "metrics=%v", metrics)
		for _, limit := range []string{"auth", "login", "emails"} {
			suite.Equal(metrics, strings.Contains(engine, `app.rateLimiter("`+limit+`")`), "metrics=%v: the requests of %s are counted", metrics, limit)
		}
		suite.Equal(metrics, strings.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/config/config.go"), "readMetrics(r)"), "metrics=%v", metrics)
		suite.Equal(metrics, strings.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/server/http.go"), "metricx.HTTP(metrics)"), "metrics=%v", metrics)
		suite.Equal(metrics, strings.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/http/routes/router.go"), "metricx.SetRoute"), "metrics=%v", metrics)
		if metrics {
			suite.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/engine/metrics_test.go"), `"/api/v1/users/me"`, "the test measures a route of the auth")
		} else {
			suite.NoFileExists(filepath.Join(cli.RootPath, metricsFile))
			assertNoTelemetryImports(suite.T(), cli.RootPath)
		}
		assertGoFilesParse(suite.T(), cli.RootPath)
	}
}

// A project created by an earlier command uses messaging when it has the
// outbox relay.
func (suite *shipwaveCliTestSuite) TestUsesMessagingFromTheProjectFiles() {
	for _, uses := range []bool{false, true} {
		cli := &ShipwaveCli{RootPath: suite.T().TempDir()}
		if uses {
			suite.Require().NoError(os.MkdirAll(filepath.Join(cli.RootPath, "internal/framework/messaging"), 0o755))
			suite.Require().NoError(os.WriteFile(filepath.Join(cli.RootPath, messagingRelayFile), nil, 0o644))
		}

		suite.Equal(uses, cli.usesMessaging())
		suite.Require().NotNil(cli.messaging, "it looks once")
		suite.Equal(uses, *cli.messaging)
	}
}

// WithAuth run by a later command keeps the messaging of the project, and
// the database and transactor files the messaging created.
func (suite *shipwaveCliTestSuite) TestWithAuthKeepsTheMessagingOfTheProject() {
	suite.T().Setenv("DATABASE_HOST", "127.0.0.1")
	suite.T().Setenv("DATABASE_PORT", "1")
	for _, messaging := range []bool{false, true} {
		var opts []NewAppOption
		if messaging {
			opts = append(opts, WithMessaging())
		}
		cli := suite.newProject(opts...)

		suite.ErrorIs(cli.WithAuth(), ErrAuthMigrations, "messaging=%v", messaging)

		engine := readFile(suite.T(), cli.RootPath, "internal/framework/engine/engine.go")
		suite.Contains(engine, "type AuthUsecases struct", "messaging=%v", messaging)
		suite.Equal(messaging, strings.Contains(engine, "app.initMessaging()"), "messaging=%v", messaging)
		suite.Equal(messaging, strings.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/config/config.go"), "readRabbitMQ(r)"), "messaging=%v", messaging)
		suite.Equal(messaging, strings.Contains(readFile(suite.T(), cli.RootPath, "cmd/main.go"), "app.Relay.Start(ctx)"), "messaging=%v", messaging)
		suite.Contains(readFile(suite.T(), cli.RootPath, "cmd/main.go"), "go app.TokenCleanup.Start(ctx)")
		suite.Contains(engine, "func (app *App) events() domain.EventPublisher", "messaging=%v", messaging)
		suite.Equal(messaging, strings.Contains(engine, "return app.Events"), "messaging=%v: the events go to the outbox", messaging)
		suite.FileExists(filepath.Join(cli.RootPath, "internal/domain/event.go"), "the usecases publish with or without messaging")
		suite.Equal(messaging, strings.Contains(readFile(suite.T(), cli.RootPath, "loadtest/compose.yaml"), "\n  rabbitmq:\n"),
			"messaging=%v: the stack of the load, replaced, keeps the RabbitMQ of the project", messaging)
		if messaging {
			messages := readFile(suite.T(), cli.RootPath, "internal/framework/messaging/messages.go")
			suite.Contains(messages, "case domain.UserBlocked:", "the messages of the account events replace the empty ones")
			suite.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/messaging/messages_test.go"), "WhenEncode_ThenTheirContract")
		}
		if !messaging {
			assertNoMessagingImports(suite.T(), cli.RootPath)
		}
		assertGoFilesParse(suite.T(), cli.RootPath)
	}
}

// WithAuth run by a later command keeps the gRPC of the project: the auth
// engine and config replace the basic ones with or without it.
func (suite *shipwaveCliTestSuite) TestWithAuthKeepsTheGRPCOfTheProject() {
	suite.T().Setenv("DATABASE_HOST", "127.0.0.1")
	suite.T().Setenv("DATABASE_PORT", "1")
	for _, grpc := range []bool{false, true} {
		var opts []NewAppOption
		if grpc {
			opts = append(opts, WithGRPC())
		}
		cli := suite.newProject(opts...)

		suite.ErrorIs(cli.WithAuth(), ErrAuthMigrations)

		engine := readFile(suite.T(), cli.RootPath, "internal/framework/engine/engine.go")
		suite.Contains(engine, "type AuthUsecases struct", "grpc=%v", grpc)
		suite.Equal(grpc, strings.Contains(engine, "app.registerGrpcServices()"), "grpc=%v", grpc)
		suite.Equal(grpc, strings.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/config/config.go"), "GRPCClients []GRPCClient"), "grpc=%v", grpc)
		suite.Equal(grpc, strings.Contains(readFile(suite.T(), cli.RootPath, "cmd/main.go"), "app.GRPC.Serve()"), "grpc=%v", grpc)
		// the gRPC server authenticates with the access tokens, as the HTTP does
		suite.Equal(grpc, strings.Contains(engine, "interceptors.NewAuthenticator(app.ValidateAccessTokenUsecase)"), "grpc=%v", grpc)
		files := projectFiles(suite.T(), cli.RootPath)
		for _, file := range []string{
			"internal/framework/grpc/interceptors/authenticator.go",
			"internal/framework/grpc/interceptors/authenticator_test.go",
		} {
			suite.Equal(grpc, slices.Contains(files, file), "%s, grpc=%v", file, grpc)
		}
		if grpc {
			suite.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/server/grpc.go"), "Auth *grpcauth.Policy",
				"the auth replaces the gRPC server")
			suite.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/server/grpc_test.go"), "suite.authenticate")
		}
		if !grpc {
			assertNoGrpcImports(suite.T(), cli.RootPath)
		}
		assertGoFilesParse(suite.T(), cli.RootPath)
	}
}

func (suite *shipwaveCliTestSuite) TestNewAppWithRouter() {
	for _, router := range []string{RouterChi, RouterGin} {
		fakeGo(suite.T())
		cli := &ShipwaveCli{RootPath: suite.T().TempDir()}

		suite.Require().NoError(cli.NewApp("github.com/acme/shop", "shop", WithRouter(strings.ToUpper(router))))

		suite.Equal(router, cli.router)
		suite.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/http/routes/router.go"), routerMarks[router].imports)
		suite.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/http/routes/routes.go"), routerMarks[router].routes)
		suite.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/http/routes/routes.go"), routerMarks[router].probes)
		assertGoFilesParse(suite.T(), cli.RootPath)
	}
}

func (suite *shipwaveCliTestSuite) TestNewAppWithInvalidRouter() {
	goLog := fakeGo(suite.T())
	parent := suite.T().TempDir()
	cli := &ShipwaveCli{RootPath: parent}

	suite.ErrorIs(cli.NewApp("github.com/acme/shop", "shop", WithRouter("echo")), ErrInvalidRouter)

	suite.Equal(parent, cli.RootPath)
	suite.NoDirExists(filepath.Join(parent, "shop"), "nothing must be created for an invalid router")
	suite.Empty(goCalls(suite.T(), goLog))
}

func (suite *shipwaveCliTestSuite) TestNewAppReturnsGoCommandError() {
	fakeGo(suite.T())
	suite.T().Setenv("FAKE_GO_FAIL", "mod init")
	cli := &ShipwaveCli{RootPath: suite.T().TempDir()}

	err := cli.NewApp("github.com/acme/shop", "shop")

	suite.Require().Error(err)
	suite.Contains(err.Error(), "go mod init github.com/acme/shop failed")
	suite.Contains(err.Error(), "fake failure", "the command output must be part of the error")
}

func (suite *shipwaveCliTestSuite) TestNewAppFailsWhenRootIsAFile() {
	fakeGo(suite.T())
	parent := suite.T().TempDir()
	suite.Require().NoError(os.WriteFile(filepath.Join(parent, "shop"), nil, 0o644))
	cli := &ShipwaveCli{RootPath: parent}

	suite.ErrorIs(cli.NewApp("github.com/acme/shop", "shop"), ErrProjectExists)
	suite.Equal(parent, cli.RootPath)
}

func (suite *shipwaveCliTestSuite) TestNewAppRefusesExistingProject() {
	goLog := fakeGo(suite.T())
	parent := suite.T().TempDir()
	envPath := filepath.Join(parent, "shop", ".env")
	suite.Require().NoError(os.Mkdir(filepath.Join(parent, "shop"), 0o755))
	suite.Require().NoError(os.WriteFile(envPath, []byte("CUSTOM=1\n"), 0o644))
	cli := &ShipwaveCli{RootPath: parent}

	suite.ErrorIs(cli.NewApp("github.com/acme/shop", "shop"), ErrProjectExists)

	content, err := os.ReadFile(envPath)
	suite.Require().NoError(err)
	suite.Equal("CUSTOM=1\n", string(content), "an existing project must not be overwritten")
	suite.Equal(parent, cli.RootPath)
	suite.Empty(goCalls(suite.T(), goLog))
}

func (suite *shipwaveCliTestSuite) TestNewAppInEmptyFolder() {
	fakeGo(suite.T())
	parent := suite.T().TempDir()
	suite.Require().NoError(os.Mkdir(filepath.Join(parent, "shop"), 0o755))
	cli := &ShipwaveCli{RootPath: parent}

	suite.Require().NoError(cli.NewApp("github.com/acme/shop", "shop"))
	suite.FileExists(filepath.Join(parent, "shop", "cmd", "main.go"))
}

// fakeShipwaveModule creates a folder with a go.mod declaring module, as a local
// clone of the shipwave framework would have.
func (suite *shipwaveCliTestSuite) fakeShipwaveModule(dir, module string) string {
	suite.Require().NoError(os.MkdirAll(dir, 0o755))
	suite.Require().NoError(os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module "+module+"\n\ngo 1.26\n"), 0o644))
	return dir
}

func (suite *shipwaveCliTestSuite) TestNewAppWithShipwavePath() {
	goLog := fakeGo(suite.T())
	shipwave := suite.fakeShipwaveModule(filepath.Join(suite.T().TempDir(), "shipwave"), ShipwaveModule)
	cli := &ShipwaveCli{RootPath: suite.T().TempDir()}

	suite.Require().NoError(cli.NewApp("github.com/acme/shop", "shop", WithShipwavePath(shipwave)))

	suite.Equal([]string{
		"mod init github.com/acme/shop",
		"mod edit -replace " + ShipwaveModule + "=" + shipwave,
		"mod tidy",
	}, goCalls(suite.T(), goLog), "the replace must be in go.mod before go mod tidy runs")
}

func (suite *shipwaveCliTestSuite) TestNewAppWithRelativeShipwavePath() {
	goLog := fakeGo(suite.T())
	parent := suite.T().TempDir()
	shipwave := suite.fakeShipwaveModule(filepath.Join(parent, "shipwave"), ShipwaveModule)
	cli := &ShipwaveCli{RootPath: parent}

	// relative to the folder where the command runs, not to the new project
	suite.Require().NoError(cli.NewApp("shop", "shop", WithShipwavePath("./shipwave/")))

	suite.Contains(goCalls(suite.T(), goLog), "mod edit -replace "+ShipwaveModule+"="+shipwave)
}

func (suite *shipwaveCliTestSuite) TestNewAppWithInvalidShipwavePath() {
	goLog := fakeGo(suite.T())
	parent := suite.T().TempDir()
	noGoMod := filepath.Join(parent, "empty")
	suite.Require().NoError(os.Mkdir(noGoMod, 0o755))
	otherModule := suite.fakeShipwaveModule(filepath.Join(parent, "other"), "github.com/acme/other")

	for name, path := range map[string]string{
		"missing folder": filepath.Join(parent, "nope"),
		"no go.mod":      noGoMod,
		"other module":   otherModule,
	} {
		cli := &ShipwaveCli{RootPath: parent}

		suite.ErrorIs(cli.NewApp("shop", "shop", WithShipwavePath(path)), ErrInvalidShipwavePath, name)
		suite.Equal(parent, cli.RootPath, name)
		suite.NoDirExists(filepath.Join(parent, "shop"), "%s: nothing must be created", name)
	}
	suite.Empty(goCalls(suite.T(), goLog))
}

func (suite *shipwaveCliTestSuite) TestNewAppReturnsReplaceError() {
	fakeGo(suite.T())
	suite.T().Setenv("FAKE_GO_FAIL", "mod edit")
	shipwave := suite.fakeShipwaveModule(filepath.Join(suite.T().TempDir(), "shipwave"), ShipwaveModule)
	cli := &ShipwaveCli{RootPath: suite.T().TempDir()}

	err := cli.NewApp("shop", "shop", WithShipwavePath(shipwave))

	suite.Require().Error(err)
	suite.Contains(err.Error(), "go mod edit -replace")
}

func (suite *shipwaveCliTestSuite) TestNewAppRejectsInvalidNames() {
	parent := suite.T().TempDir()

	for _, tc := range []struct{ full, name string }{
		{"acme/", ""},
		{"github.com/acme/shop", "store"},
		{"github.com/Acme/Shop", "Shop"},
		{"../shop", "shop"},
	} {
		cli := &ShipwaveCli{RootPath: parent}

		suite.ErrorIs(cli.NewApp(tc.full, tc.name), ErrInvalidAppName, tc)
		suite.Equal(parent, cli.RootPath, tc)
	}

	entries, err := os.ReadDir(parent)
	suite.Require().NoError(err)
	suite.Empty(entries, "nothing must be created for an invalid name")
}

func (suite *shipwaveCliTestSuite) TestParseAppName() {
	for name, want := range map[string][2]string{
		"shop":                    {"shop", "shop"},
		"  Shop ":                 {"shop", "shop"},
		"github.com/Acme/Shop":    {"github.com/acme/shop", "shop"},
		"gitlab.com/acme/my-shop": {"gitlab.com/acme/my-shop", "my-shop"},
		"acme/shop_v2":            {"acme/shop_v2", "shop_v2"},
	} {
		full, project, err := ParseAppName(name)

		suite.Require().NoError(err, name)
		suite.Equal(want[0], full, name)
		suite.Equal(want[1], project, name)
	}
}

func (suite *shipwaveCliTestSuite) TestParseAppNameRejectsInvalidNames() {
	for _, name := range []string{
		"",
		"   ",
		"acme/",
		"/shop",
		"acme//shop",
		"../shop",
		"./shop",
		"acme/..",
		"my shop",
		"shop.",
		"shop?",
		`acme\shop`,
	} {
		_, _, err := ParseAppName(name)

		suite.ErrorIs(err, ErrInvalidAppName, "%q", name)
	}
}

// newProject creates a basic project in a temp dir with NewApp, the same way
// "shipwave new" does, and returns a fresh CLI rooted at it, with no config
// loaded, as the next CLI command would see it.
func (suite *shipwaveCliTestSuite) newProject(opts ...NewAppOption) *ShipwaveCli {
	fakeGo(suite.T())
	parent := suite.T().TempDir()
	creator := &ShipwaveCli{RootPath: parent}
	suite.Require().NoError(creator.NewApp("github.com/acme/shop", "shop", opts...))

	return &ShipwaveCli{RootPath: creator.RootPath, plur: pluralize.NewClient(), Version: DevelVersion}
}

func (suite *shipwaveCliTestSuite) TestWithAuth() {
	goLog := fakeGo(suite.T())
	// nothing listens on port 1: the migrations fail fast and touch no real database
	suite.T().Setenv("DATABASE_HOST", "127.0.0.1")
	suite.T().Setenv("DATABASE_PORT", "1")

	parent := suite.T().TempDir()
	cli := &ShipwaveCli{RootPath: parent}
	suite.Require().NoError(cli.NewApp("github.com/acme/shop", "shop"))

	err := cli.WithAuth()

	suite.ErrorIs(err, ErrAuthMigrations)

	files := projectFiles(suite.T(), cli.RootPath)
	suite.Contains(files, "internal/framework/http/handlers/auth.go", "files are generated before the migrations run")
	suite.Contains(files, "internal/framework/mail/smtp_mailer.go")
	suite.Contains(readFile(suite.T(), cli.RootPath, "cmd/main.go"), "go app.TokenCleanup.Start(ctx)", "the full main.go must replace the basic one")
	suite.Contains(readFile(suite.T(), cli.RootPath, "cmd/main.go"), "os.Exit(runCommand(os.Args[1:]))", "the full main.go runs the commands")
	suite.Contains(readFile(suite.T(), cli.RootPath, "Makefile"), "\ngrant:\n", "the full Makefile must replace the basic one")
	for file := range loadtestAuthFiles {
		suite.Contains(files, "loadtest/"+file, "the load test of the auth")
	}
	suite.Contains(readFile(suite.T(), cli.RootPath, "loadtest/compose.yaml"), "\n  seed:\n", "the stack seeds the users")
	suite.Contains(readFile(suite.T(), cli.RootPath, "loadtest/load.env"), "REFRESH_TOKEN_TRANSPORT=both", "the full load.env replaces the basic one")
	suite.Contains(files, "internal/framework/commands/commands.go")
	suite.Contains(files, "internal/framework/commands/commands_test.go")
	suite.Contains(files, "internal/domain/role.go")
	suite.Contains(files, "internal/usecase/users.go")
	suite.Contains(files, "internal/domain/user_block_test.go")
	suite.Contains(files, "internal/usecase/admin_users.go")
	suite.Contains(files, "internal/usecase/admin_users_test.go")
	suite.Contains(files, "internal/framework/http/handlers/admin_users.go")
	suite.Contains(files, "internal/framework/http/handlers/admin_users_test.go")
	for _, file := range []string{
		"internal/domain/admin_action.go",
		"internal/domain/account_events.go",
		"internal/domain/event.go",
		"internal/mocks/admin_action_repository.go",
		"internal/mocks/events_recorder.go",
		"internal/framework/models/admin_action.go",
		"internal/framework/repository/gorm/admin_action_repository.go",
		"internal/framework/repository/gorm/admin_action_repository_test.go",
		"internal/framework/repository/gorm/admin_race_test.go",
		"internal/framework/http/handlers/admin_actions.go",
	} {
		suite.Contains(files, file)
	}
	suite.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/http/routes/routes.go"), "handlers.AdminActions.ListActions")
	suite.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/http/routes/routes.go"), "handlers.AdminUsers.ListUsers", "the admin routes")
	suite.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/http/routes/routes.go"), `probes.GET("/readyz", handlers.Health.Readiness)`, "the probes stay")
	suite.Contains(readFile(suite.T(), cli.RootPath, "cmd/main.go"), "app.Drain()", "the full main.go drains too")
	suite.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/engine/engine.go"), "type AuthUsecases struct")
	suite.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/engine/engine_test.go"), "WhenInitServices_ThenWiresEverything")
	suite.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/config/config.go"), "RefreshCookie authcookie.RefreshToken", "the full config must replace the basic one")
	suite.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/config/config_test.go"), "Test_GivenCookieSettings_WhenFromEnv_ThenBuildsTheRefreshCookie")
	migrations, readErr := os.ReadDir(filepath.Join(cli.RootPath, "migrations"))
	suite.Require().NoError(readErr)
	suite.Len(migrations, 2)
	assertGoFilesParse(suite.T(), cli.RootPath)

	suite.Equal(
		[]string{"mod init github.com/acme/shop", "mod tidy", "mod tidy"},
		goCalls(suite.T(), goLog),
		"go mod tidy must run again for the auth dependencies",
	)
}

// WithAuth run by a later command, on a project made with another router,
// writes the auth routes for that router.
func (suite *shipwaveCliTestSuite) TestWithAuthKeepsTheRouterOfTheProject() {
	suite.T().Setenv("DATABASE_HOST", "127.0.0.1")
	suite.T().Setenv("DATABASE_PORT", "1")
	cli := suite.newProject(WithRouter(RouterGin))
	before := readFile(suite.T(), cli.RootPath, "internal/framework/http/routes/router.go")

	suite.ErrorIs(cli.WithAuth(), ErrAuthMigrations)

	routes := readFile(suite.T(), cli.RootPath, "internal/framework/http/routes/routes.go")
	suite.Contains(routes, routerMarks[RouterGin].sessionRoute)
	suite.Contains(routes, "stdMiddleware(middlewares.AuthMiddleware.Middleware)")
	suite.Equal(before, readFile(suite.T(), cli.RootPath, "internal/framework/http/routes/router.go"))
	assertGoFilesParse(suite.T(), cli.RootPath)
}

func (suite *shipwaveCliTestSuite) TestWithAuthWithoutDotEnv() {
	cli := &ShipwaveCli{RootPath: suite.T().TempDir()}

	suite.ErrorIs(cli.WithAuth(), ErrConfigNotLoaded)
}

func (suite *shipwaveCliTestSuite) TestCommandsLoadConfigOnDemand() {
	cli := suite.newProject()

	// shipwave make entity / make migration run on a CLI with no config loaded
	suite.Require().NoError(cli.NewEntity("cars"))
	suite.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/http/handlers/car.go"), `"github.com/acme/shop/internal/usecase"`)

	suite.Require().NoError(cli.CreateMigration("create_cars_table"))
	entries, err := os.ReadDir(filepath.Join(cli.RootPath, "migrations"))
	suite.Require().NoError(err)
	suite.Len(entries, 2)

	suite.Require().NoError(cli.InitMigrator())
	suite.NotNil(cli.Migrator)
}

func (suite *shipwaveCliTestSuite) TestCommandsWithoutDotEnv() {
	cli := &ShipwaveCli{RootPath: suite.T().TempDir()}

	suite.ErrorIs(cli.NewEntity("cars"), ErrConfigNotLoaded)
	suite.ErrorIs(cli.CreateMigration("create_cars_table"), ErrConfigNotLoaded)
	suite.ErrorIs(cli.InitMigrator(), ErrConfigNotLoaded)
	suite.Nil(cli.Migrator)
}

func (suite *shipwaveCliTestSuite) TestNewEntity() {
	cli := newTestCli(suite.T(), "github.com/acme/shop", "postgres")

	// a plural name is turned into a singular entity
	suite.Require().NoError(cli.NewEntity("cars"))

	suite.ElementsMatch([]string{
		"internal/domain/car.go",
		"internal/domain/pagination.go",
		"internal/domain/transactor.go",
		"internal/framework/models/car.go",
		"internal/framework/repository/gorm/car_repository.go",
		"internal/framework/repository/gorm/transactor.go",
		"internal/framework/repository/sql/car_repository.go",
		"internal/mocks/car_repository.go",
		"internal/framework/database/db.go",
		"internal/framework/database/db_test.go",
		"internal/usecase/car.go",
		"internal/usecase/car_test.go",
		"internal/usecase/pagination.go",
		"internal/framework/http/handlers/car.go",
		"internal/framework/http/handlers/car_test.go",
		"internal/framework/http/handlers/pagination.go",
		"internal/framework/http/handlers/request.go",
		"internal/framework/http/handlers/response.go",
		"internal/framework/http/handlers/response_test.go",
	}, projectFiles(suite.T(), cli.RootPath))

	assertGoFilesParse(suite.T(), cli.RootPath)

	// the five usecases in one file, and the handler of their routes in another
	usecases := readFile(suite.T(), cli.RootPath, "internal/usecase/car.go")
	for _, uc := range []string{"CreateCarUsecase", "GetCarByIDUsecase", "ListCarUsecase", "UpdateCarUsecase", "DeleteCarUsecase"} {
		suite.Contains(usecases, "type "+uc+" struct", uc)
	}
	handler := readFile(suite.T(), cli.RootPath, "internal/framework/http/handlers/car.go")
	suite.Contains(handler, `"github.com/acme/shop/internal/usecase"`)
	suite.Contains(handler, "Update *usecase.UpdateCarUsecase")
	suite.Contains(handler, "// List answers GET /cars?page=&page_size=.")
}

func (suite *shipwaveCliTestSuite) TestNewEntityCompoundName() {
	cli := newTestCli(suite.T(), "github.com/acme/shop", "postgres")

	suite.Require().NoError(cli.NewEntity("OrderItems"))

	files := projectFiles(suite.T(), cli.RootPath)
	suite.Contains(files, "internal/domain/order_item.go")
	suite.Contains(files, "internal/usecase/order_item.go")
	suite.Contains(files, "internal/framework/http/handlers/order_item.go")
	suite.Contains(readFile(suite.T(), cli.RootPath, "internal/framework/http/handlers/order_item.go"), "// Get answers GET /order-items/{id}.", "the path of the routes is the kebab plural")
	assertGoFilesParse(suite.T(), cli.RootPath)
}

func (suite *shipwaveCliTestSuite) TestNewEntityDoesNotOverwriteAnExistingEntity() {
	cli := newTestCli(suite.T(), "github.com/acme/shop", "postgres")
	suite.Require().NoError(cli.NewEntity("cars"))
	domainFile := filepath.Join(cli.RootPath, "internal/domain/car.go")
	suite.Require().NoError(os.WriteFile(domainFile, []byte("// user code\n"), 0o644))

	suite.ErrorIs(cli.NewEntity("car"), templates.ErrFileExists)
	suite.Equal("// user code\n", readFile(suite.T(), cli.RootPath, "internal/domain/car.go"))
}

func (suite *shipwaveCliTestSuite) TestNewEntitiesShareFiles() {
	cli := newTestCli(suite.T(), "github.com/acme/shop", "postgres")

	// pagination.go, response.go and the transactor are shared: the second entity keeps them
	suite.Require().NoError(cli.NewEntity("cars"))
	suite.Require().NoError(cli.NewEntity("drivers"))

	files := projectFiles(suite.T(), cli.RootPath)
	suite.Contains(files, "internal/domain/car.go")
	suite.Contains(files, "internal/domain/driver.go")
	suite.Contains(files, "internal/domain/pagination.go")
	suite.Contains(files, "internal/domain/transactor.go")
	suite.Contains(files, "internal/framework/repository/gorm/transactor.go")
	assertGoFilesParse(suite.T(), cli.RootPath)
}

func (suite *shipwaveCliTestSuite) TestNewEntityWithoutProjectStructure() {
	cli := newTestCli(suite.T(), "github.com/acme/shop", "postgres")
	suite.Require().NoError(os.RemoveAll(filepath.Join(cli.RootPath, "internal")))

	suite.Error(cli.NewEntity("cars"))
}

// TestExitGracefullyHelper is not a real test: TestExitGracefully runs it in a
// child process, because ExitGracefully calls os.Exit.
func (suite *shipwaveCliTestSuite) TestExitGracefullyHelper() {
	mode := os.Getenv("SHIPWAVE_TEST_EXIT_MODE")
	if mode == "" {
		suite.T().Skip("only runs as a child process of TestExitGracefully")
	}

	cli := &ShipwaveCli{}
	switch mode {
	case "error":
		cli.ExitGracefully(errors.New("boom"), "hint")
	case "message":
		cli.ExitGracefully(nil, "all good")
	default:
		cli.ExitGracefully(nil)
	}
}

func (suite *shipwaveCliTestSuite) TestExitGracefully() {
	cases := map[string]int{
		"error":   1,
		"message": 0,
		"ok":      0,
	}

	for mode, wantCode := range cases {
		cmd := exec.Command(os.Args[0],
			"-test.run=^TestShipwaveCliTestSuite$",
			"-testify.m=^TestExitGracefullyHelper$",
		)
		cmd.Env = append(os.Environ(), "SHIPWAVE_TEST_EXIT_MODE="+mode)
		out, err := cmd.CombinedOutput()

		code := 0
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			code = exitErr.ExitCode()
		} else {
			suite.Require().NoError(err, mode)
		}

		suite.Equal(wantCode, code, "%s: %s", mode, out)
		switch mode {
		case "error":
			suite.Contains(string(out), "Error: boom", mode)
			suite.Contains(string(out), "hint", mode)
		case "message":
			suite.Contains(string(out), "all good", mode)
		case "ok":
			suite.Contains(string(out), "Finished!", mode)
		}
	}
}
