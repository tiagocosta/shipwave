package domake

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/cli/app"
	"github.com/tiagocosta/shipwave/cli/internal/testutil"
	"github.com/tiagocosta/shipwave/cli/templates"
)

type makeCmdTestSuite struct {
	suite.Suite
	root   string
	output *bytes.Buffer
}

func TestMakeCmdTestSuite(t *testing.T) {
	suite.Run(t, new(makeCmdTestSuite))
}

// SetupTest creates a basic project, as "shipwave new" does.
func (suite *makeCmdTestSuite) SetupTest() {
	testutil.IsolateEnv(suite.T())
	testutil.FakeGo(suite.T())
	suite.output = testutil.CaptureOutput(suite.T())

	creator := app.NewShipwaveCli()
	creator.RootPath = suite.T().TempDir()
	suite.Require().NoError(creator.NewApp("github.com/acme/shop", "shop"))
	suite.root = creator.RootPath
	suite.output.Reset()
}

// run executes "shipwave make <args>" in dir with a fresh CLI, as a new
// invocation of the binary would.
func (suite *makeCmdTestSuite) runIn(dir string, args ...string) error {
	cli := app.NewShipwaveCli()
	cli.RootPath = dir

	cmd := NewMakeCmd(cli)
	cmd.SetArgs(args)
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	return cmd.Execute()
}

func (suite *makeCmdTestSuite) run(args ...string) error {
	return suite.runIn(suite.root, args...)
}

func (suite *makeCmdTestSuite) assertFile(rel string) {
	suite.FileExists(filepath.Join(suite.root, filepath.FromSlash(rel)))
}

func (suite *makeCmdTestSuite) TestMakeHandler() {
	suite.Require().NoError(suite.run("handler", "ResetPassword"))

	suite.assertFile("internal/framework/http/handlers/reset_password.go")
	suite.Contains(suite.output.String(), "ResetPassword handler created")
}

func (suite *makeCmdTestSuite) TestMakeHandlerTwiceKeepsTheUserCode() {
	suite.Require().NoError(suite.run("handler", "login"))
	path := filepath.Join(suite.root, "internal/framework/http/handlers/login.go")
	suite.Require().NoError(os.WriteFile(path, []byte("// user code\n"), 0o644))

	suite.ErrorIs(suite.run("handler", "login"), templates.ErrFileExists)

	content, err := os.ReadFile(path)
	suite.Require().NoError(err)
	suite.Equal("// user code\n", string(content))
}

func (suite *makeCmdTestSuite) TestMakeEntityTwice() {
	suite.Require().NoError(suite.run("entity", "cars"))

	suite.ErrorIs(suite.run("entity", "cars"), templates.ErrFileExists)
}

func (suite *makeCmdTestSuite) TestMakeMiddleware() {
	suite.Require().NoError(suite.run("middleware", "rate_limit"))

	suite.assertFile("internal/framework/http/middlewares/rate_limit.go")
	suite.Contains(suite.output.String(), "rate_limit middleware created")
}

func (suite *makeCmdTestSuite) TestMakeGrpcService() {
	creator := app.NewShipwaveCli()
	creator.RootPath = suite.T().TempDir()
	// the same module as SetupTest's: the .env loaded there stays in the
	// process environment, as it would not between two runs of the binary
	suite.Require().NoError(creator.NewApp("github.com/acme/shop", "shop", app.WithGRPC()))
	suite.root = creator.RootPath
	suite.output.Reset()

	suite.Require().NoError(suite.run("grpc-service", "OrderItem"))

	suite.assertFile("proto/orderitem/v1/orderitem.proto")
	suite.assertFile("internal/framework/grpc/servers/order_item.go")
	suite.assertFile("internal/framework/grpc/servers/order_item_test.go")
	out := suite.output.String()
	suite.Contains(out, "OrderItemService gRPC service created")
	suite.Contains(out, "make proto")
	suite.Contains(out, "orderitemv1.RegisterOrderItemServiceServer(app.GRPC.Server, servers.NewOrderItemServer())")
	suite.Contains(out, `"github.com/acme/shop/internal/framework/grpc/orderitemv1"`)
}

func (suite *makeCmdTestSuite) TestMakeHttpClient() {
	suite.Require().NoError(suite.run("http-client", "PaymentGateway"))

	suite.assertFile("internal/domain/payment_gateway_client.go")
	suite.assertFile("internal/framework/clients/paymentgateway/client.go")
	suite.assertFile("internal/framework/clients/paymentgateway/client_test.go")
	suite.assertFile("internal/mocks/payment_gateway_client.go")
	suite.Equal(`loading project configurations
done!
payment-gateway HTTP client created:
	internal/domain/payment_gateway_client.go
	internal/framework/clients/paymentgateway/client.go
	internal/framework/clients/paymentgateway/client_test.go
	internal/mocks/payment_gateway_client.go
next steps:
	1. write the calls of the service in internal/framework/clients/paymentgateway/client.go, and their port in internal/domain/payment_gateway_client.go
	2. add the client to Clients (internal/framework/engine/engine.go):
		PaymentGateway domain.PaymentGatewayClient
	3. create it in initHttpClients:
		paymentGatewayHTTP, err := app.httpClient("payment-gateway")
		if err != nil {
			return err
		}
		app.Clients.PaymentGateway = paymentgateway.NewClient(paymentGatewayHTTP)
	   with the imports:
		"github.com/acme/shop/internal/domain"
		"github.com/acme/shop/internal/framework/clients/paymentgateway"
	   and configure it in testConfig (internal/framework/engine/engine_test.go), before its return:
		cfg.HTTPClients = append(cfg.HTTPClients, config.HTTPClient{Name: "payment-gateway", Settings: httpclient.Settings{BaseURL: "http://127.0.0.1:1"}})
	4. configure the service in .env (on Kubernetes, in deploy/k8s/config.env, the token in secrets.env):
		HTTP_CLIENT_SERVICES=payment-gateway
		HTTP_CLIENT_PAYMENT_GATEWAY_BASE_URL=https://...
		HTTP_CLIENT_PAYMENT_GATEWAY_TOKEN=
	5. give app.Clients.PaymentGateway to the usecases that call it, and test them with mocks.PaymentGatewayClientMock
	6. run: go mod tidy (the mock may need a dependency the project does not have yet)
`, suite.output.String())
}

func (suite *makeCmdTestSuite) TestMakeHttpClientTwiceKeepsTheFiles() {
	suite.Require().NoError(suite.run("http-client", "billing"))
	adapter := filepath.Join(suite.root, "internal/framework/clients/billing/client.go")
	suite.Require().NoError(os.WriteFile(adapter, []byte("package billing // mine\n"), 0o644))

	suite.ErrorIs(suite.run("http-client", "billing"), templates.ErrFileExists)

	mine, err := os.ReadFile(adapter)
	suite.Require().NoError(err)
	suite.Equal("package billing // mine\n", string(mine))
}

func (suite *makeCmdTestSuite) TestMakeGrpcServiceWithoutGRPC() {
	suite.ErrorIs(suite.run("grpc-service", "billing"), app.ErrNoGRPC)

	suite.NoDirExists(filepath.Join(suite.root, "proto"))
}

// newMessagingProject makes the project of the command one with messaging.
func (suite *makeCmdTestSuite) newMessagingProject() {
	creator := app.NewShipwaveCli()
	creator.RootPath = suite.T().TempDir()
	// the same module as SetupTest's, as in TestMakeGrpcService
	suite.Require().NoError(creator.NewApp("github.com/acme/shop", "shop", app.WithMessaging()))
	suite.root = creator.RootPath
	suite.output.Reset()
}

func (suite *makeCmdTestSuite) TestMakeConsumer() {
	suite.newMessagingProject()

	suite.Require().NoError(suite.run("consumer", "SendWelcomeEmail", "--event", "users.activated"))

	suite.assertFile("internal/framework/messaging/consumers/send_welcome_email.go")
	suite.assertFile("internal/framework/messaging/consumers/send_welcome_email_test.go")
	out := suite.output.String()
	suite.Contains(out, "SendWelcomeEmail consumer created")
	suite.Contains(out, "var SendWelcomeEmailQueue = amqpx.Queue{")
	suite.Contains(out, `Name:     "shop.send-welcome-email",`)
	suite.Contains(out, `Key: "users.activated"`)
	suite.Contains(out, "app.Consumers.Handle(messaging.SendWelcomeEmailQueue, consumers.NewSendWelcomeEmail())")
	suite.Contains(out, `"github.com/acme/shop/internal/framework/messaging/consumers"`)
	suite.Contains(out, "\t1. declare its queue")
	suite.Contains(out, "\t3. register the consumer")
	suite.NotContains(out, "declare the exchange")
}

func (suite *makeCmdTestSuite) TestMakeConsumerFromAnotherApp() {
	suite.newMessagingProject()

	suite.Require().NoError(suite.run("consumer", "ChargeOrder", "--event", "orders.paid", "--from", "billing"))

	suite.assertFile("internal/framework/messaging/consumers/charge_order.go")
	out := suite.output.String()
	suite.Contains(out, "\t1. declare the exchange of the event in internal/framework/messaging/topology.go, unless it is there, and add BillingEvents to exchanges:\n"+
		"\t\tconst BillingEvents = \"billing.events\"\n"+
		"\t2. declare its queue")
	suite.Contains(out, `Bindings: []amqpx.Binding{{Exchange: BillingEvents, Key: "orders.paid"}},`)
	suite.Contains(out, "\t3. decode the event")
	suite.Contains(out, "\t4. register the consumer")
}

func (suite *makeCmdTestSuite) TestMakeConsumerFromAnInvalidApp() {
	suite.newMessagingProject()

	suite.ErrorIs(suite.run("consumer", "audit", "--event", "orders.paid", "--from", "acme/billing"), app.ErrInvalidSource)
}

func (suite *makeCmdTestSuite) TestMakeConsumerWithoutTheEvent() {
	err := suite.run("consumer", "audit")

	suite.ErrorContains(err, `required flag(s) "event" not set`)
}

func (suite *makeCmdTestSuite) TestMakeConsumerWithoutMessaging() {
	suite.ErrorIs(suite.run("consumer", "audit", "--event", "users.activated"), app.ErrNoMessaging)

	suite.NoDirExists(filepath.Join(suite.root, "internal/framework/messaging"))
}

func (suite *makeCmdTestSuite) TestMakeMigration() {
	suite.Require().NoError(suite.run("migration", "create_cars_table"))

	entries, err := os.ReadDir(filepath.Join(suite.root, "migrations"))
	suite.Require().NoError(err)
	suite.Require().Len(entries, 2)
	for _, e := range entries {
		suite.Contains(e.Name(), "_create_cars_table.")
	}
	suite.Contains(suite.output.String(), "create_cars_table migration created")
}

func (suite *makeCmdTestSuite) TestMakeEntity() {
	suite.Require().NoError(suite.run("entity", "cars"))

	suite.assertFile("internal/domain/car.go")
	suite.assertFile("internal/usecase/car.go")
	suite.assertFile("internal/framework/http/handlers/car.go")

	handler, err := os.ReadFile(filepath.Join(suite.root, "internal/framework/http/handlers/car.go"))
	suite.Require().NoError(err)
	suite.Contains(string(handler), `"github.com/acme/shop/internal/usecase"`, "the app name must come from the project's .env")

	out := suite.output.String()
	suite.Contains(out, "domain entity created")
	suite.Contains(out, "next steps:")
	suite.Contains(out, "shipwave make migration create_cars_table")
	suite.Contains(out, "app.Handlers.Car = handlers.NewCarHandler(handlers.CarUsecases{")
	suite.Contains(out, "Car *handlers.CarHandler")
	suite.Contains(out, `public.GET("/cars/{id}", handlers.Car.Get)`)
	suite.NotContains(out, "routes_test.go", "a project without the auth has no routes test")
}

func (suite *makeCmdTestSuite) TestMakeEntityCompoundNames() {
	// the forms the entity Example documents all create the order_item entity
	for _, name := range []string{"OrderItem", "order_item", "order_items"} {
		suite.SetupTest()

		suite.Require().NoError(suite.run("entity", name), name)
		suite.assertFile("internal/domain/order_item.go")
		suite.assertFile("internal/usecase/order_item.go")
	}
}

func (suite *makeCmdTestSuite) TestCommandsOutsideAProject() {
	outside := suite.T().TempDir()

	for _, args := range [][]string{
		{"entity", "cars"},
		{"migration", "create_cars_table"},
		{"grpc-service", "billing"},
		{"http-client", "billing"},
		{"consumer", "audit", "--event", "users.activated"},
	} {
		suite.ErrorIs(suite.runIn(outside, args...), app.ErrConfigNotLoaded, args)
	}

	// handler and middleware need no config, but the project folders
	suite.Error(suite.runIn(outside, "handler", "login"))
	suite.Error(suite.runIn(outside, "middleware", "auth"))

	entries, err := os.ReadDir(outside)
	suite.Require().NoError(err)
	suite.Empty(entries, "nothing must be created outside a project")
}

func (suite *makeCmdTestSuite) TestWithoutSubcommand() {
	err := suite.run()

	suite.Require().Error(err)
	suite.Contains(err.Error(), "subcommand required")
}

func (suite *makeCmdTestSuite) TestUnknownSubcommand() {
	err := suite.run("controller", "cars")

	suite.Require().Error(err)
	suite.Contains(err.Error(), "unknown command")
}

func (suite *makeCmdTestSuite) TestSubcommandsRequireExactlyOneName() {
	for _, sub := range []string{"consumer", "entity", "grpc-service", "http-client", "handler", "middleware", "migration"} {
		suite.Error(suite.run(sub), "%s without a name", sub)
		suite.Error(suite.run(sub, "a", "b"), "%s with two names", sub)
	}
}

func (suite *makeCmdTestSuite) TestSubcommandsAreRegistered() {
	var names []string
	for _, c := range NewMakeCmd(app.NewShipwaveCli()).Commands() {
		names = append(names, c.Name())
	}

	suite.ElementsMatch([]string{"consumer", "entity", "grpc-service", "http-client", "handler", "middleware", "migration"}, names)
}
