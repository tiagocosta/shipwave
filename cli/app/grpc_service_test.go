package app

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/tiagocosta/shipwave/cli/templates"
)

func (suite *shipwaveCliTestSuite) TestCreateGrpcService() {
	cli := suite.newProject(WithGRPC())
	before := projectFiles(suite.T(), cli.RootPath)

	service, err := cli.CreateGrpcService("billing")

	suite.Require().NoError(err)
	suite.Equal(GrpcService{
		Name:       "BillingService",
		Proto:      "proto/billing/v1/billing.proto",
		Server:     "internal/framework/grpc/servers/billing.go",
		ServerTest: "internal/framework/grpc/servers/billing_test.go",
		Imports: []string{
			"github.com/acme/shop/internal/framework/grpc/billingv1",
			"github.com/acme/shop/internal/framework/grpc/servers",
		},
		Register: []string{
			"billingv1.RegisterBillingServiceServer(app.GRPC.Server, servers.NewBillingServer())",
		},
	}, service)
	suite.ElementsMatch(append(before, service.Proto, service.Server, service.ServerTest),
		projectFiles(suite.T(), cli.RootPath), "only the service files are created")

	proto := readFile(suite.T(), cli.RootPath, service.Proto)
	suite.Contains(proto, "\npackage billing.v1;\n")
	suite.Contains(proto, "\nservice BillingService {\n")
	server := readFile(suite.T(), cli.RootPath, service.Server)
	suite.Contains(server, `"github.com/acme/shop/internal/framework/grpc/billingv1"`)
	suite.Contains(server, "func NewBillingServer() *BillingServer")
	suite.NotContains(server, "auth.", "no auth without --with-auth")
	suite.Contains(readFile(suite.T(), cli.RootPath, service.ServerTest), "func TestBillingServerTestSuite(")
	assertGoFilesParse(suite.T(), cli.RootPath)
}

func (suite *shipwaveCliTestSuite) TestCreateGrpcServiceNames() {
	cli := suite.newProject(WithGRPC())

	for name, want := range map[string]GrpcService{
		"OrderItem":      {Name: "OrderItemService", Proto: "proto/orderitem/v1/orderitem.proto", Server: "internal/framework/grpc/servers/order_item.go"},
		"order_item":     {Name: "OrderItemService", Proto: "proto/orderitem/v1/orderitem.proto", Server: "internal/framework/grpc/servers/order_item.go"},
		"order-item":     {Name: "OrderItemService", Proto: "proto/orderitem/v1/orderitem.proto", Server: "internal/framework/grpc/servers/order_item.go"},
		"BillingService": {Name: "BillingService", Proto: "proto/billing/v1/billing.proto", Server: "internal/framework/grpc/servers/billing.go"},
		"users2":         {Name: "Users2Service", Proto: "proto/users2/v1/users2.proto", Server: "internal/framework/grpc/servers/users_2.go"},
	} {
		service, err := cli.CreateGrpcService(name)
		suite.Require().NoError(err, name)

		suite.Equal(want.Name, service.Name, name)
		suite.Equal(want.Proto, service.Proto, name)
		suite.Equal(want.Server, service.Server, name)
		for _, file := range []string{service.Proto, service.Server, service.ServerTest} {
			suite.Require().NoError(os.Remove(filepath.Join(cli.RootPath, file)))
		}
	}
}

func (suite *shipwaveCliTestSuite) TestCreateGrpcServiceWithAnInvalidName() {
	cli := suite.newProject(WithGRPC())
	before := projectFiles(suite.T(), cli.RootPath)

	for _, name := range []string{"2fa", "service", "_", "-"} {
		_, err := cli.CreateGrpcService(name)

		suite.ErrorIs(err, ErrInvalidServiceName, name)
	}
	suite.Equal(before, projectFiles(suite.T(), cli.RootPath), "nothing is created")
}

func (suite *shipwaveCliTestSuite) TestCreateGrpcServiceWithoutGRPC() {
	cli := suite.newProject()
	before := projectFiles(suite.T(), cli.RootPath)

	_, err := cli.CreateGrpcService("billing")

	suite.ErrorIs(err, ErrNoGRPC)
	suite.Equal(before, projectFiles(suite.T(), cli.RootPath), "nothing is created")
	suite.NoDirExists(filepath.Join(cli.RootPath, "proto"))
}

func (suite *shipwaveCliTestSuite) TestCreateGrpcServiceOutsideAProject() {
	cli := &ShipwaveCli{RootPath: suite.T().TempDir()}

	_, err := cli.CreateGrpcService("billing")

	suite.ErrorIs(err, ErrConfigNotLoaded)
}

// A service is created whole or not at all: when one of its files exists,
// none is created and the existing one is kept.
func (suite *shipwaveCliTestSuite) TestCreateGrpcServiceKeepsTheExistingFiles() {
	cli := suite.newProject(WithGRPC())
	server := filepath.Join(cli.RootPath, "internal/framework/grpc/servers/billing.go")
	suite.Require().NoError(os.WriteFile(server, []byte("// user code\n"), 0o644))

	_, err := cli.CreateGrpcService("billing")

	suite.ErrorIs(err, templates.ErrFileExists)
	suite.ErrorContains(err, "internal/framework/grpc/servers/billing.go")
	suite.Equal("// user code\n", readFile(suite.T(), cli.RootPath, "internal/framework/grpc/servers/billing.go"))
	suite.NoFileExists(filepath.Join(cli.RootPath, "proto/billing/v1/billing.proto"))

	suite.Require().NoError(os.Remove(server))
	_, err = cli.CreateGrpcService("billing")
	suite.Require().NoError(err)
	_, err = cli.CreateGrpcService("billing")
	suite.ErrorIs(err, templates.ErrFileExists, "twice")
}

// With the auth, the service is registered with its auth rule.
func (suite *shipwaveCliTestSuite) TestCreateGrpcServiceWithAuth() {
	suite.T().Setenv("DATABASE_HOST", "127.0.0.1")
	suite.T().Setenv("DATABASE_PORT", "1")
	cli := suite.newProject(WithGRPC())
	suite.Require().ErrorIs(cli.WithAuth(), ErrAuthMigrations)

	service, err := cli.CreateGrpcService("billing")

	suite.Require().NoError(err)
	suite.True(slices.Contains(service.Imports, "github.com/tiagocosta/shipwave/pkg/grpcauth"))
	suite.Equal([]string{
		"billingv1.RegisterBillingServiceServer(app.GRPC.Server, servers.NewBillingServer())",
		"app.GRPC.Auth.Service(billingv1.BillingService_ServiceDesc.ServiceName, grpcauth.Required)",
	}, service.Register)
	suite.Contains(readFile(suite.T(), cli.RootPath, service.Server), "auth.GetAuthenticatedUser(ctx)")
	assertGoFilesParse(suite.T(), cli.RootPath)
}
