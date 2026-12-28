package newapp

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/cli/app"
	"github.com/tiagocosta/shipwave/cli/internal/testutil"
)

type newAppCmdTestSuite struct {
	suite.Suite
	parent string
	goLog  string
	output *bytes.Buffer
	cli    *app.ShipwaveCli
}

func TestNewAppCmdTestSuite(t *testing.T) {
	suite.Run(t, new(newAppCmdTestSuite))
}

func (suite *newAppCmdTestSuite) SetupTest() {
	testutil.IsolateEnv(suite.T())
	suite.goLog = testutil.FakeGo(suite.T())
	suite.output = testutil.CaptureOutput(suite.T())

	suite.parent = suite.T().TempDir()
	suite.cli = app.NewShipwaveCli()
	suite.cli.RootPath = suite.parent
}

// run executes "shipwave new <args>" from the parent folder.
func (suite *newAppCmdTestSuite) run(args ...string) error {
	cmd := NewAppCmd(suite.cli)
	cmd.SetArgs(args)
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	return cmd.Execute()
}

func (suite *newAppCmdTestSuite) read(rel string) string {
	b, err := os.ReadFile(filepath.Join(suite.parent, filepath.FromSlash(rel)))
	suite.Require().NoError(err)
	return string(b)
}

func (suite *newAppCmdTestSuite) TestNewApp() {
	suite.Require().NoError(suite.run("shop"))

	suite.Equal(filepath.Join(suite.parent, "shop"), suite.cli.RootPath)
	suite.Contains(suite.read("shop/.env"), "\nAPP_NAME=shop\n")
	suite.FileExists(filepath.Join(suite.parent, "shop/cmd/main.go"))
	suite.NoFileExists(filepath.Join(suite.parent, "shop/internal/framework/http/handlers/auth.go"), "auth is opt-in")
	suite.NoFileExists(filepath.Join(suite.parent, "shop/internal/framework/server/grpc.go"), "gRPC is opt-in")
	suite.Equal([]string{"mod init shop", "mod tidy"}, testutil.GoCalls(suite.T(), suite.goLog))
	suite.Contains(suite.output.String(), "Creating project 'shop'")
}

func (suite *newAppCmdTestSuite) TestNewAppWithModulePath() {
	suite.Require().NoError(suite.run("github.com/Acme/Shop"))

	// the module path is lowercased and the folder is its last element
	suite.DirExists(filepath.Join(suite.parent, "shop"))
	suite.Contains(suite.read("shop/.env"), "\nAPP_NAME=github.com/acme/shop\n")
	suite.Contains(suite.read("shop/.env"), "\nDATABASE_NAME=shop\n")
	suite.Equal([]string{"mod init github.com/acme/shop", "mod tidy"}, testutil.GoCalls(suite.T(), suite.goLog))
	suite.Contains(suite.output.String(), "Creating project 'shop'")
}

func (suite *newAppCmdTestSuite) TestNewAppWithAuth() {
	// nothing listens on port 1: the migrations fail fast and touch no real database
	suite.T().Setenv("DATABASE_HOST", "127.0.0.1")
	suite.T().Setenv("DATABASE_PORT", "1")

	err := suite.run("shop", "--with-auth")

	suite.ErrorIs(err, app.ErrAuthMigrations)
	suite.FileExists(filepath.Join(suite.parent, "shop/internal/framework/http/handlers/auth.go"))
	suite.FileExists(filepath.Join(suite.parent, "shop/internal/framework/mail/smtp_mailer.go"))
	suite.Contains(suite.output.String(), "creating auth structure")
}

func (suite *newAppCmdTestSuite) TestNewAppReturnsGoCommandError() {
	suite.T().Setenv("FAKE_GO_FAIL", "mod tidy")

	err := suite.run("shop")

	suite.Require().Error(err)
	suite.Contains(err.Error(), "go mod tidy failed")
}

func (suite *newAppCmdTestSuite) TestRequiresExactlyOneName() {
	suite.Error(suite.run())
	suite.Error(suite.run("shop", "store"))

	entries, err := os.ReadDir(suite.parent)
	suite.Require().NoError(err)
	suite.Empty(entries)
}

func (suite *newAppCmdTestSuite) TestInvalidNames() {
	for _, name := range []string{"acme/", "my shop", "../shop", "acme//shop", "shop."} {
		suite.ErrorIs(suite.run(name), app.ErrInvalidAppName, "%q", name)
	}

	entries, err := os.ReadDir(suite.parent)
	suite.Require().NoError(err)
	suite.Empty(entries, "nothing must be created for an invalid name")
	suite.Empty(testutil.GoCalls(suite.T(), suite.goLog))
	suite.NotContains(suite.output.String(), "Creating project")
}

func (suite *newAppCmdTestSuite) TestExistingProject() {
	suite.Require().NoError(suite.run("shop"))
	envPath := filepath.Join(suite.parent, "shop", ".env")
	suite.Require().NoError(os.WriteFile(envPath, []byte("CUSTOM=1\n"), 0o644))

	// a new invocation of the binary, from the same folder
	suite.cli = app.NewShipwaveCli()
	suite.cli.RootPath = suite.parent

	suite.ErrorIs(suite.run("shop"), app.ErrProjectExists)
	suite.Equal("CUSTOM=1\n", suite.read("shop/.env"), "an existing project must not be overwritten")
}

func (suite *newAppCmdTestSuite) TestWithAuthFlag() {
	flag := NewAppCmd(suite.cli).Flags().Lookup("with-auth")

	suite.Require().NotNil(flag)
	suite.Equal("false", flag.DefValue)
	suite.Equal("Includes the authentication structure in the project", flag.Usage)
}

func (suite *newAppCmdTestSuite) TestWithGRPCFlag() {
	flag := NewAppCmd(suite.cli).Flags().Lookup("with-grpc")

	suite.Require().NotNil(flag)
	suite.Equal("false", flag.DefValue)
	suite.Equal("Includes the gRPC server and clients in the project", flag.Usage)
}

func (suite *newAppCmdTestSuite) TestNewAppWithGRPC() {
	suite.Require().NoError(suite.run("shop", "--with-grpc"))

	suite.FileExists(filepath.Join(suite.parent, "shop/internal/framework/server/grpc.go"))
	suite.DirExists(filepath.Join(suite.parent, "shop/proto"))
	suite.Contains(suite.read("shop/.env"), "\nGRPC_SERVER_PORT=\n")
}

func (suite *newAppCmdTestSuite) TestWithMessagingFlag() {
	flag := NewAppCmd(suite.cli).Flags().Lookup("with-messaging")

	suite.Require().NotNil(flag)
	suite.Equal("false", flag.DefValue)
	suite.Equal("Includes event publishing to RabbitMQ, through an outbox", flag.Usage)
}

func (suite *newAppCmdTestSuite) TestNewAppWithMessaging() {
	suite.Require().NoError(suite.run("shop", "--with-messaging"))

	suite.FileExists(filepath.Join(suite.parent, "shop/internal/framework/messaging/relay.go"))
	suite.Contains(suite.read("shop/.env"), "\nRABBITMQ_URL=")
}

func (suite *newAppCmdTestSuite) TestWithTracingFlag() {
	flag := NewAppCmd(suite.cli).Flags().Lookup("with-tracing")

	suite.Require().NotNil(flag)
	suite.Equal("false", flag.DefValue)
	suite.Equal("Includes OpenTelemetry tracing of the requests, exported to an OTLP collector", flag.Usage)
}

func (suite *newAppCmdTestSuite) TestNewAppWithTracing() {
	suite.Require().NoError(suite.run("shop", "--with-tracing"))

	suite.FileExists(filepath.Join(suite.parent, "shop/internal/framework/engine/tracing.go"))
	suite.Contains(suite.read("shop/.env"), "\nOTEL_EXPORTER_OTLP_ENDPOINT=")
}

func (suite *newAppCmdTestSuite) TestWithMetricsFlag() {
	flag := NewAppCmd(suite.cli).Flags().Lookup("with-metrics")

	suite.Require().NotNil(flag)
	suite.Equal("false", flag.DefValue)
	suite.Equal("Includes OpenTelemetry metrics of the requests and the runtime, exported with OTLP", flag.Usage)
}

func (suite *newAppCmdTestSuite) TestNewAppWithMetrics() {
	suite.Require().NoError(suite.run("shop", "--with-metrics"))

	suite.FileExists(filepath.Join(suite.parent, "shop/internal/framework/engine/metrics.go"))
	suite.NoFileExists(filepath.Join(suite.parent, "shop/internal/framework/engine/tracing.go"), "the metrics without the tracing")
	suite.Contains(suite.read("shop/.env"), "\nOTEL_EXPORTER_OTLP_METRICS_ENDPOINT=")
}

func (suite *newAppCmdTestSuite) TestNewAppWithAuthAndGRPC() {
	suite.T().Setenv("DATABASE_HOST", "127.0.0.1")
	suite.T().Setenv("DATABASE_PORT", "1")

	suite.ErrorIs(suite.run("shop", "--with-auth", "--with-grpc"), app.ErrAuthMigrations)

	engine := suite.read("shop/internal/framework/engine/engine.go")
	suite.Contains(engine, "type AuthUsecases struct")
	suite.Contains(engine, "app.registerGrpcServices()", "the auth engine keeps gRPC")
	suite.Contains(suite.read("shop/internal/framework/server/grpc.go"), "Auth *grpcauth.Policy")
	suite.FileExists(filepath.Join(suite.parent, "shop/internal/framework/grpc/interceptors/authenticator.go"))
}

func (suite *newAppCmdTestSuite) TestShipwavePathFlag() {
	flag := NewAppCmd(suite.cli).Flags().Lookup("shipwave-path")

	suite.Require().NotNil(flag)
	suite.Empty(flag.DefValue, "the published shipwave module is used by default")
}

func (suite *newAppCmdTestSuite) TestRouterFlag() {
	cmd := NewAppCmd(suite.cli)
	flag := cmd.Flags().Lookup("router")

	suite.Require().NotNil(flag)
	suite.Equal("std", flag.DefValue)
	suite.Equal("HTTP router of the project: std, chi, gin", flag.Usage)

	complete, ok := cmd.GetFlagCompletionFunc("router")
	suite.Require().True(ok)
	routers, directive := complete(cmd, []string{"shop"}, "")
	suite.Equal([]string{"std", "chi", "gin"}, routers)
	suite.Equal(cobra.ShellCompDirectiveNoFileComp, directive)
}

func (suite *newAppCmdTestSuite) TestNewAppWithRouter() {
	suite.Require().NoError(suite.run("shop", "--router", "chi"))

	suite.Contains(suite.read("shop/internal/framework/http/routes/router.go"), `"github.com/go-chi/chi/v5"`)
	suite.Contains(suite.read("shop/internal/framework/http/routes/routes.go"), "func RegisterRoutes(r chi.Router,")
}

func (suite *newAppCmdTestSuite) TestNewAppWithAuthAndRouter() {
	suite.T().Setenv("DATABASE_HOST", "127.0.0.1")
	suite.T().Setenv("DATABASE_PORT", "1")

	suite.ErrorIs(suite.run("shop", "--with-auth", "--router", "gin"), app.ErrAuthMigrations)

	routes := suite.read("shop/internal/framework/http/routes/routes.go")
	suite.Contains(routes, "func RegisterRoutes(r *gin.Engine,")
	suite.Contains(routes, `sessions.DELETE("/:session_id"`)
}

func (suite *newAppCmdTestSuite) TestNewAppWithInvalidRouter() {
	err := suite.run("shop", "--router", "echo")

	suite.ErrorIs(err, app.ErrInvalidRouter)
	entries, readErr := os.ReadDir(suite.parent)
	suite.Require().NoError(readErr)
	suite.Empty(entries, "nothing must be created for an invalid router")
	suite.Empty(testutil.GoCalls(suite.T(), suite.goLog))
	suite.NotContains(suite.output.String(), "Creating project")
}

func (suite *newAppCmdTestSuite) TestNewAppWithShipwavePath() {
	shipwave := filepath.Join(suite.T().TempDir(), "shipwave")
	suite.Require().NoError(os.Mkdir(shipwave, 0o755))
	suite.Require().NoError(os.WriteFile(filepath.Join(shipwave, "go.mod"), []byte("module "+app.ShipwaveModule+"\n"), 0o644))

	suite.Require().NoError(suite.run("shop", "--shipwave-path", shipwave))

	suite.Equal([]string{
		"mod init shop",
		"mod edit -replace " + app.ShipwaveModule + "=" + shipwave,
		"mod tidy",
	}, testutil.GoCalls(suite.T(), suite.goLog))
}

func (suite *newAppCmdTestSuite) TestNewAppWithInvalidShipwavePath() {
	suite.ErrorIs(suite.run("shop", "--shipwave-path", suite.T().TempDir()), app.ErrInvalidShipwavePath)

	entries, err := os.ReadDir(suite.parent)
	suite.Require().NoError(err)
	suite.Empty(entries)
}
