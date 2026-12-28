package app

import (
	"os"
	"path/filepath"

	"github.com/tiagocosta/shipwave/cli/templates"
)

func (suite *shipwaveCliTestSuite) TestCreateConsumer() {
	cli := suite.newProject(WithMessaging())
	before := projectFiles(suite.T(), cli.RootPath)

	consumer, err := cli.CreateConsumer("SendWelcomeEmail", "users.activated", "")

	suite.Require().NoError(err)
	suite.Equal(Consumer{
		Name:         "SendWelcomeEmail",
		Handler:      "internal/framework/messaging/consumers/send_welcome_email.go",
		HandlerTest:  "internal/framework/messaging/consumers/send_welcome_email_test.go",
		ExchangeName: "EventsExchange",
		Queue: []string{
			"var SendWelcomeEmailQueue = amqpx.Queue{",
			`	Name:     "shop.send-welcome-email",`,
			`	Bindings: []amqpx.Binding{{Exchange: EventsExchange, Key: "users.activated"}},`,
			"	Retry:    []time.Duration{time.Second, 10 * time.Second, time.Minute},",
			"}",
		},
		Imports: []string{
			"github.com/acme/shop/internal/framework/messaging/consumers",
		},
		Register: "app.Consumers.Handle(messaging.SendWelcomeEmailQueue, consumers.NewSendWelcomeEmail())",
	}, consumer)
	suite.ElementsMatch(append(before, consumer.Handler, consumer.HandlerTest),
		projectFiles(suite.T(), cli.RootPath), "only the consumer files are created")

	handler := readFile(suite.T(), cli.RootPath, consumer.Handler)
	suite.Contains(handler, "package consumers\n")
	suite.Contains(handler, `"github.com/acme/shop/internal/framework/messaging"`)
	suite.Contains(handler, "var _ messaging.Handler = (*SendWelcomeEmail)(nil)")
	suite.Contains(handler, "func NewSendWelcomeEmail() *SendWelcomeEmail")
	suite.Contains(handler, "// SendWelcomeEmail consumes the users.activated events, from messaging.SendWelcomeEmailQueue:")
	suite.Contains(handler, "For an event of this app, decode its message\n// instead (messaging.<Event>Message, in messages.go).\ntype sendWelcomeEmailMessage struct {")
	test := readFile(suite.T(), cli.RootPath, consumer.HandlerTest)
	suite.Contains(test, "func TestSendWelcomeEmailTestSuite(")
	suite.Contains(test, `suite.ErrorContains(err, "decode users.activated")`)
	suite.Contains(test, `amqp.Delivery{Type: "users.activated", Body: []byte(`+"`"+`{"id":1}`+"`"+`)}`)
	suite.NotContains(test, "AppId")
	assertGoFilesParse(suite.T(), cli.RootPath)
}

// An event of another app: the queue is bound to its exchange, which the
// topology declares too, and the consumer decodes its own copy of the
// contract.
func (suite *shipwaveCliTestSuite) TestCreateConsumerFromAnotherApp() {
	cli := suite.newProject(WithMessaging())
	before := projectFiles(suite.T(), cli.RootPath)

	consumer, err := cli.CreateConsumer("ChargeOrder", "orders.paid", "billing-api")

	suite.Require().NoError(err)
	suite.Equal(Consumer{
		Name:         "ChargeOrder",
		Handler:      "internal/framework/messaging/consumers/charge_order.go",
		HandlerTest:  "internal/framework/messaging/consumers/charge_order_test.go",
		Exchange:     `const BillingApiEvents = "billing-api.events"`,
		ExchangeName: "BillingApiEvents",
		Queue: []string{
			"var ChargeOrderQueue = amqpx.Queue{",
			`	Name:     "shop.charge-order",`,
			`	Bindings: []amqpx.Binding{{Exchange: BillingApiEvents, Key: "orders.paid"}},`,
			"	Retry:    []time.Duration{time.Second, 10 * time.Second, time.Minute},",
			"}",
		},
		Imports: []string{
			"github.com/acme/shop/internal/framework/messaging/consumers",
		},
		Register: "app.Consumers.Handle(messaging.ChargeOrderQueue, consumers.NewChargeOrder())",
	}, consumer)
	suite.ElementsMatch(append(before, consumer.Handler, consumer.HandlerTest),
		projectFiles(suite.T(), cli.RootPath), "only the consumer files are created")

	handler := readFile(suite.T(), cli.RootPath, consumer.Handler)
	suite.Contains(handler, "// ChargeOrder consumes the orders.paid events of billing-api, from messaging.ChargeOrderQueue:")
	suite.Contains(handler, "// of the orders.paid events of billing-api, this app's copy of their contract.")
	suite.Contains(handler, "// move.\ntype chargeOrderMessage struct {")
	suite.NotContains(handler, "messages.go")
	test := readFile(suite.T(), cli.RootPath, consumer.HandlerTest)
	suite.Contains(test, `amqp.Delivery{AppId: "billing-api", Type: "orders.paid", Body: []byte(`+"`"+`{"id":1}`+"`"+`)}`)
	suite.Contains(test, "// billing-api can add fields to the event without breaking the consumer.\n"+
		"func (suite *chargeOrderTestSuite) Test_GivenFieldsItDoesNotDeclare_WhenHandle_ThenSucceeds() {")
	suite.Contains(test, `{"id":1,"added_later":true}`)
	assertGoFilesParse(suite.T(), cli.RootPath)
}

// --from with the name of the project is an event of this app.
func (suite *shipwaveCliTestSuite) TestCreateConsumerFromThisApp() {
	cli := suite.newProject(WithMessaging())

	consumer, err := cli.CreateConsumer("audit", "orders.paid", "shop")

	suite.Require().NoError(err)
	suite.Empty(consumer.Exchange)
	suite.Equal(`	Bindings: []amqpx.Binding{{Exchange: EventsExchange, Key: "orders.paid"}},`, consumer.Queue[2])
	suite.NotContains(readFile(suite.T(), cli.RootPath, consumer.HandlerTest), "AppId")
}

func (suite *shipwaveCliTestSuite) TestCreateConsumerFromAnInvalidApp() {
	cli := suite.newProject(WithMessaging())
	before := projectFiles(suite.T(), cli.RootPath)

	for _, from := range []string{"2shop", "-shop", "shop events", "acme/shop", "shop*", "_"} {
		_, err := cli.CreateConsumer("audit", "orders.paid", from)

		suite.ErrorIs(err, ErrInvalidSource, from)
	}
	suite.Equal(before, projectFiles(suite.T(), cli.RootPath), "nothing is created")
}

func (suite *shipwaveCliTestSuite) TestCreateConsumerNames() {
	cli := suite.newProject(WithMessaging())

	for name, want := range map[string]Consumer{
		"SendWelcomeEmail":   {Name: "SendWelcomeEmail", Handler: "internal/framework/messaging/consumers/send_welcome_email.go", Register: "app.Consumers.Handle(messaging.SendWelcomeEmailQueue, consumers.NewSendWelcomeEmail())"},
		"send_welcome_email": {Name: "SendWelcomeEmail", Handler: "internal/framework/messaging/consumers/send_welcome_email.go", Register: "app.Consumers.Handle(messaging.SendWelcomeEmailQueue, consumers.NewSendWelcomeEmail())"},
		"send-welcome-email": {Name: "SendWelcomeEmail", Handler: "internal/framework/messaging/consumers/send_welcome_email.go", Register: "app.Consumers.Handle(messaging.SendWelcomeEmailQueue, consumers.NewSendWelcomeEmail())"},
		"AuditConsumer":      {Name: "Audit", Handler: "internal/framework/messaging/consumers/audit.go", Register: "app.Consumers.Handle(messaging.AuditQueue, consumers.NewAudit())"},
		"sync2":              {Name: "Sync2", Handler: "internal/framework/messaging/consumers/sync_2.go", Register: "app.Consumers.Handle(messaging.Sync2Queue, consumers.NewSync2())"},
	} {
		consumer, err := cli.CreateConsumer(name, "users.activated", "")
		suite.Require().NoError(err, name)

		suite.Equal(want.Name, consumer.Name, name)
		suite.Equal(want.Handler, consumer.Handler, name)
		suite.Equal(want.Register, consumer.Register, name)
		for _, file := range []string{consumer.Handler, consumer.HandlerTest} {
			suite.Require().NoError(os.Remove(filepath.Join(cli.RootPath, file)))
		}
	}
}

func (suite *shipwaveCliTestSuite) TestCreateConsumerEvents() {
	cli := suite.newProject(WithMessaging())

	for i, event := range []string{"users.activated", "users.*", "orders.#", "#", "billing.invoice-paid", "v2.orders_paid.*"} {
		name := "c" + string(rune('a'+i))
		consumer, err := cli.CreateConsumer(name, event, "")

		suite.Require().NoError(err, event)
		suite.Contains(consumer.Queue[2], `Key: "`+event+`"`, event)
	}
}

func (suite *shipwaveCliTestSuite) TestCreateConsumerWithAnInvalidNameOrEvent() {
	cli := suite.newProject(WithMessaging())
	before := projectFiles(suite.T(), cli.RootPath)

	for _, name := range []string{"2fa", "consumer", "_", "-", ""} {
		_, err := cli.CreateConsumer(name, "users.activated", "")

		suite.ErrorIs(err, ErrInvalidConsumerName, name)
	}
	for _, event := range []string{"", "users.", ".users", "users..activated", "users activated", "users.act*", `users."x"`} {
		_, err := cli.CreateConsumer("audit", event, "")

		suite.ErrorIs(err, ErrInvalidEvent, event)
	}
	suite.Equal(before, projectFiles(suite.T(), cli.RootPath), "nothing is created")
}

func (suite *shipwaveCliTestSuite) TestCreateConsumerWithoutMessaging() {
	cli := suite.newProject()
	before := projectFiles(suite.T(), cli.RootPath)

	_, err := cli.CreateConsumer("audit", "users.activated", "")

	suite.ErrorIs(err, ErrNoMessaging)
	suite.Equal(before, projectFiles(suite.T(), cli.RootPath), "nothing is created")
}

func (suite *shipwaveCliTestSuite) TestCreateConsumerOutsideAProject() {
	cli := &ShipwaveCli{RootPath: suite.T().TempDir()}

	_, err := cli.CreateConsumer("audit", "users.activated", "")

	suite.ErrorIs(err, ErrConfigNotLoaded)
}

// A consumer is created whole or not at all: when one of its files exists,
// none is created and the existing one is kept.
func (suite *shipwaveCliTestSuite) TestCreateConsumerKeepsTheExistingFiles() {
	cli := suite.newProject(WithMessaging())
	test := filepath.Join(cli.RootPath, "internal/framework/messaging/consumers/audit_test.go")
	suite.Require().NoError(os.MkdirAll(filepath.Dir(test), 0o755))
	suite.Require().NoError(os.WriteFile(test, []byte("// user code\n"), 0o644))

	_, err := cli.CreateConsumer("audit", "users.activated", "")

	suite.ErrorIs(err, templates.ErrFileExists)
	suite.ErrorContains(err, "internal/framework/messaging/consumers/audit_test.go")
	suite.Equal("// user code\n", readFile(suite.T(), cli.RootPath, "internal/framework/messaging/consumers/audit_test.go"))
	suite.NoFileExists(filepath.Join(cli.RootPath, "internal/framework/messaging/consumers/audit.go"))

	suite.Require().NoError(os.Remove(test))
	_, err = cli.CreateConsumer("audit", "users.activated", "")
	suite.Require().NoError(err)
	_, err = cli.CreateConsumer("audit", "users.activated", "")
	suite.ErrorIs(err, templates.ErrFileExists, "twice")
}
