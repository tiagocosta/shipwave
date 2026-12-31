//go:build e2e

package e2e

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/modules/rabbitmq"
)

// messagingProjects creates, once, the projects with --with-messaging: basic,
// and with auth and gRPC.
func (suite *e2eTestSuite) messagingProjects() (basic, full string) {
	basic = filepath.Join(suite.workDir, "mshop")
	full = filepath.Join(suite.workDir, "mgstore")
	if _, err := os.Stat(basic); err == nil {
		return basic, full
	}

	res := suite.shipwaveCli(suite.workDir, "new", "mshop", "--with-messaging", "--shipwave-path", suite.shipwaveDir)
	suite.Require().Zero(res.code, res.out)
	res = suite.shipwaveCli(suite.workDir, "new", "github.com/acme/mgstore", "--with-auth", "--with-grpc", "--with-messaging",
		"--router", "chi", "--shipwave-path", suite.shipwaveDir)
	suite.Require().DirExists(full, res.out)
	suite.Contains(res.out, "the auth migrations could not be applied", "nothing listens on the database port")
	return basic, full
}

func (suite *e2eTestSuite) TestMessagingProjects() {
	basic, full := suite.messagingProjects()

	for _, dir := range []string{basic, full} {
		suite.FileExists(filepath.Join(dir, "internal/framework/messaging/relay.go"))
		suite.assertProjectWorks(dir)
	}
}

// A project created without --with-messaging has no messaging code: not even
// the dependency.
func (suite *e2eTestSuite) TestProjectsWithoutMessagingDoNotDependOnIt() {
	for _, dir := range []string{suite.basic, suite.auth, suite.grpcBasic, suite.grpcAuth} {
		res := suite.goTool(dir, "list", "-deps", "./...")
		suite.Require().Zero(res.code, res.out)
		suite.NotContains(res.out, "github.com/rabbitmq/amqp091-go", dir)
		suite.NoFileExists(filepath.Join(dir, "internal/framework/messaging/relay.go"), dir)
	}
}

// liveTest runs in the generated project, against a real PostgreSQL and
// RabbitMQ. TestMessagingLive: an event published in a use case's transaction
// reaches a queue of another app, through the outbox and the relay; one
// published in a transaction that rolls back does not. TestConsumersLive: the
// consumers run a handler once per message (the inbox), retry a failure and
// dead-letter a permanent one.
const liveTest = `package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/require"
	"github.com/tiagocosta/shipwave/pkg/amqpx"
	"github.com/tiagocosta/shipwave/pkg/requestid"
	"mshop/internal/domain"
	gormdb "mshop/internal/framework/database"
	"mshop/internal/framework/config"
	"mshop/internal/framework/messaging"
	gormrepo "mshop/internal/framework/repository/gorm"
)

func TestMessagingLive(t *testing.T) {
	cfg, err := config.Load(filepath.Join("..", "..", "..", ".env"))
	require.NoError(t, err)
	cfg.RabbitMQ.RelayInterval = 50 * time.Millisecond
	app, err := New(cfg)
	require.NoError(t, err)
	require.NotNil(t, app.Relay, "RABBITMQ_URL is set")
	ctx := context.Background()

	// a queue of another app, bound to the events of this one
	conn, err := amqp.Dial(cfg.RabbitMQ.URL)
	require.NoError(t, err)
	defer conn.Close()
	ch, err := conn.Channel()
	require.NoError(t, err)
	q, err := ch.QueueDeclare("", false, true, true, false, nil)
	require.NoError(t, err)
	require.NoError(t, ch.QueueBind(q.Name, "orders.*", messaging.EventsExchange, false, nil))
	deliveries, err := ch.Consume(q.Name, "", true, true, false, false, nil)
	require.NoError(t, err)

	transactor := gormrepo.NewTransactor(gormdb.NewGormDB(app.DB.DBType, app.DB.Pool))
	errRollback := errors.New("rollback")
	require.ErrorIs(t, transactor.WithinTransaction(ctx, func(ctx context.Context) error {
		require.NoError(t, app.Events.Publish(ctx, domain.OrderPaid{OrderID: 1}))
		return errRollback
	}), errRollback)
	// published by a request, whose id goes on with the events
	require.NoError(t, transactor.WithinTransaction(requestid.With(ctx, "live-req-1"), func(ctx context.Context) error {
		return app.Events.Publish(ctx, domain.OrderPaid{OrderID: 2}, domain.OrderPaid{OrderID: 3})
	}))

	relayCtx, stop := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() {
		app.Relay.Start(relayCtx)
		close(stopped)
	}()

	var bodies, ids []string
	timeout := time.After(15 * time.Second)
	for len(bodies) < 2 {
		select {
		case d := <-deliveries:
			require.Equal(t, "orders.paid", d.RoutingKey)
			require.Equal(t, "orders.paid", d.Type)
			require.Equal(t, "mshop", d.AppId)
			require.Equal(t, "application/json", d.ContentType)
			require.Equal(t, amqp.Persistent, d.DeliveryMode)
			require.Equal(t, "live-req-1", d.Headers[requestid.MetadataKey])
			bodies, ids = append(bodies, string(d.Body)), append(ids, d.MessageId)
		case <-timeout:
			t.Fatalf("published only %v", bodies)
		}
	}
	require.Equal(t, []string{` + "`" + `{"order_id":2}` + "`" + `, ` + "`" + `{"order_id":3}` + "`" + `}, bodies, "in order")
	require.NotEqual(t, ids[0], ids[1])
	select {
	case d := <-deliveries:
		t.Fatalf("the rolled back event was published: %s", d.Body)
	case <-time.After(500 * time.Millisecond):
	}

	var pending, published int
	require.NoError(t, app.DB.Pool.QueryRow("SELECT count(*) FROM outbox WHERE published_at IS NULL").Scan(&pending))
	require.NoError(t, app.DB.Pool.QueryRow("SELECT count(*) FROM outbox WHERE published_at IS NOT NULL").Scan(&published))
	require.Zero(t, pending)
	require.Equal(t, 2, published, "the rolled back event was never stored")
	var ofTheRequest int
	require.NoError(t, app.DB.Pool.QueryRow("SELECT count(*) FROM outbox WHERE request_id = 'live-req-1'").Scan(&ofTheRequest))
	require.Equal(t, 2, ofTheRequest)

	stop()
	<-stopped
	broker := app.Broker
	app.Shutdown(ctx)
	require.False(t, broker.Connected(), "Shutdown closes the broker")
}

func TestConsumersLive(t *testing.T) {
	cfg, err := config.Load(filepath.Join("..", "..", "..", ".env"))
	require.NoError(t, err)
	cfg.RabbitMQ.RelayInterval = 50 * time.Millisecond
	app, err := New(cfg)
	require.NoError(t, err)
	require.NotNil(t, app.Consumers, "RABBITMQ_URL is set")
	ctx := context.Background()

	// declared by the test, as topology.go would
	q := amqpx.Queue{
		Name:     "mshop.live",
		Bindings: []amqpx.Binding{{Exchange: messaging.EventsExchange, Key: "orders.*"}},
		Retry:    []time.Duration{200 * time.Millisecond},
	}
	ch, err := app.Broker.Channel()
	require.NoError(t, err)
	defer ch.Close()
	require.NoError(t, amqpx.DeclareQueue(ch, q))

	// the attempts of each order the handler saw, and their request ids
	var mu sync.Mutex
	attempts := map[uint][]int{}
	requestIDs := map[uint][]string{}
	app.Consumers.Handle(q, messaging.HandlerFunc(func(ctx context.Context, d amqp.Delivery) error {
		var e messaging.OrderPaidMessage
		if err := json.Unmarshal(d.Body, &e); err != nil {
			return amqpx.Permanent(err)
		}
		mu.Lock()
		attempts[e.OrderID] = append(attempts[e.OrderID], amqpx.Attempt(d))
		id, _ := requestid.From(ctx)
		requestIDs[e.OrderID] = append(requestIDs[e.OrderID], id)
		mu.Unlock()
		switch {
		case e.OrderID == 11 && amqpx.Attempt(d) == 1:
			return errors.New("database down")
		case e.OrderID == 12:
			return fmt.Errorf("order 12 %w", domain.ErrNotFound)
		}
		return nil
	}))
	served := make(chan error, 1)
	go func() { served <- app.Consumers.Serve() }()
	relayCtx, stop := context.WithCancel(ctx)
	defer stop()
	go app.Relay.Start(relayCtx)

	// through the outbox and the relay
	require.NoError(t, app.Events.Publish(requestid.With(ctx, "live-req-2"), domain.OrderPaid{OrderID: 10}, domain.OrderPaid{OrderID: 11}, domain.OrderPaid{OrderID: 12}))
	// the same message twice, and one without an id, straight to the exchange
	for _, id := range []string{"dup-1", "dup-1", ""} {
		require.NoError(t, app.Broker.PublishConfirmed(ctx, messaging.EventsExchange, "orders.paid",
			amqp.Publishing{MessageId: id, Body: []byte(` + "`" + `{"order_id":20}` + "`" + `)}))
	}

	want := map[uint][]int{10: {1}, 11: {1, 2}, 12: {1}, 20: {1}}
	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return fmt.Sprint(attempts) == fmt.Sprint(want)
	}, 15*time.Second, 50*time.Millisecond, "the handler runs once per message, and again after a failure")

	var dead []amqp.Delivery
	require.Eventually(t, func() bool {
		d, ok, err := ch.Get(amqpx.DeadLetterQueue(q.Name), true)
		require.NoError(t, err)
		if ok {
			dead = append(dead, d)
		}
		return len(dead) == 2
	}, 5*time.Second, 50*time.Millisecond)
	errorsOf := map[string]any{}
	for _, d := range dead {
		errorsOf[d.MessageId] = d.Headers[amqpx.ErrorHeader]
	}
	require.Contains(t, errorsOf, "", "the message without id")
	require.Equal(t, "the message has no MessageId, which the inbox needs", errorsOf[""])
	delete(errorsOf, "")
	for _, reason := range errorsOf {
		require.Equal(t, "order 12 not found", reason, "a domain error is not retried")
	}

	time.Sleep(500 * time.Millisecond)
	mu.Lock()
	require.Equal(t, fmt.Sprint(want), fmt.Sprint(attempts), "nothing ran again")
	require.Equal(t, []string{"live-req-2"}, requestIDs[10], "the handler logs with the request that published the event")
	require.Equal(t, []string{"live-req-2", "live-req-2"}, requestIDs[11], "the retry keeps it")
	require.Len(t, requestIDs[20], 1)
	require.Regexp(t, "^[0-9a-f]{32}$", requestIDs[20][0], "a message without one gets a new one")
	mu.Unlock()
	var processed int
	require.NoError(t, app.DB.Pool.QueryRow("SELECT count(*) FROM inbox WHERE consumer = 'mshop.live'").Scan(&processed))
	require.Equal(t, 3, processed, "10, 11 and dup-1: the failed ones were rolled back")

	stop()
	app.Shutdown(ctx)
	require.NoError(t, <-served)
}
`

// orderEvents is an event of the domain, without json tags, and the patch
// that gives it its message in messaging.Encode, as a user would add them.
const orderEvents = `package domain

type OrderPaid struct {
	OrderID uint
}

func (OrderPaid) EventName() string { return "orders.paid" }
`

// withOrderPaid adds domain.OrderPaid and its message to the project, until
// the test ends.
func (suite *e2eTestSuite) withOrderPaid(dir string) {
	eventFile := filepath.Join(dir, "internal/domain/order_events.go")
	suite.Require().NoError(os.WriteFile(eventFile, []byte(orderEvents), 0o644))
	messagesFile := filepath.Join(dir, "internal/framework/messaging/messages.go")
	messages, err := os.ReadFile(messagesFile)
	suite.Require().NoError(err)
	suite.T().Cleanup(func() {
		_ = os.Remove(eventFile)
		_ = os.WriteFile(messagesFile, messages, 0o644)
	})

	patched := strings.Replace(string(messages), "import (\n", "import (\n\t\"encoding/json\"\n", 1)
	patched = strings.Replace(patched, "\tswitch event.(type) {\n\t}",
		"\tswitch e := event.(type) {\n\tcase domain.OrderPaid:\n\t\treturn json.Marshal(OrderPaidMessage{OrderID: e.OrderID})\n\t}", 1)
	patched += "\ntype OrderPaidMessage struct {\n\tOrderID uint `json:\"order_id\"`\n}\n"
	suite.Require().NotEqual(string(messages), patched)
	suite.Require().NoError(os.WriteFile(messagesFile, []byte(patched), 0o644))
}

// liveServices runs PostgreSQL, with a database for each project, and
// RabbitMQ in containers (testcontainers), and gives the environment of a
// project: its database (named after the project, as in its .env) and the
// broker. Later values win over suite.env()'s.
func (suite *e2eTestSuite) liveServices(projects ...string) (env func(project string) []string) {
	ctx := context.Background()

	pg, err := postgres.Run(ctx, "postgres:18-alpine",
		postgres.WithDatabase(projects[0]), postgres.WithUsername("postgres"), postgres.WithPassword("password"),
		postgres.BasicWaitStrategies())
	testcontainers.CleanupContainer(suite.T(), pg)
	suite.Require().NoError(err)
	for _, project := range projects[1:] {
		code, out, err := pg.Exec(ctx, []string{"psql", "-U", "postgres", "-c", "CREATE DATABASE " + project})
		suite.Require().NoError(err)
		if code != 0 {
			output, _ := io.ReadAll(out)
			suite.Require().Zero(code, string(output))
		}
	}
	pgHost, err := pg.Host(ctx)
	suite.Require().NoError(err)
	pgPort, err := pg.MappedPort(ctx, "5432/tcp")
	suite.Require().NoError(err)

	mq, err := rabbitmq.Run(ctx, "rabbitmq:4-alpine")
	testcontainers.CleanupContainer(suite.T(), mq)
	suite.Require().NoError(err)
	mqURL, err := mq.AmqpURL(ctx)
	suite.Require().NoError(err)

	return func(project string) []string {
		return []string{"DATABASE_HOST=" + pgHost, "DATABASE_PORT=" + pgPort.Port(), "DATABASE_NAME=" + project, "RABBITMQ_URL=" + mqURL}
	}
}

// withLiveTest writes liveTest, and domain.OrderPaid with its message, to
// the basic messaging project, until the test ends.
func (suite *e2eTestSuite) withLiveTest(dir string) {
	suite.withOrderPaid(dir)
	testFile := filepath.Join(dir, "internal/framework/engine/messaging_live_test.go")
	suite.Require().NoError(os.WriteFile(testFile, []byte(liveTest), 0o644))
	suite.T().Cleanup(func() { _ = os.Remove(testFile) })
}

// TestMessagingLive runs liveTest in the basic messaging project, with its
// migration (outbox and inbox) applied by "shipwave migrate up". PostgreSQL
// and RabbitMQ run in containers: the test is skipped without Docker.
func (suite *e2eTestSuite) TestMessagingLive() {
	testcontainers.SkipIfProviderIsNotHealthy(suite.T())
	basic, _ := suite.messagingProjects()
	env := suite.liveServices("mshop")("mshop")

	res := suite.execEnv(basic, env, suite.cli, "migrate", "up")
	suite.Require().Zero(res.code, res.out)
	suite.withLiveTest(basic)

	res = suite.execEnv(basic, env, suite.realGo, "test", "-count=1", "-run", "^Test(Messaging|Consumers)Live$", "-v", "./internal/framework/engine/")
	suite.Contains(res.out, "--- PASS: TestMessagingLive")
	suite.Contains(res.out, "--- PASS: TestConsumersLive")
	suite.Zero(res.code, res.out)
}

// TestMakeConsumer creates a consumer in each messaging project, declares
// its queue and registers it with the lines the command prints, then builds
// and tests the project.
func (suite *e2eTestSuite) TestMakeConsumer() {
	basic, full := suite.messagingProjects()

	for _, dir := range []string{basic, full} {
		suite.Run(filepath.Base(dir), func() { suite.makeConsumer(dir) })
	}
}

func (suite *e2eTestSuite) makeConsumer(dir string) {
	topologyPath := filepath.Join(dir, "internal/framework/messaging/topology.go")
	enginePath := filepath.Join(dir, "internal/framework/engine/engine.go")
	topology, err := os.ReadFile(topologyPath)
	suite.Require().NoError(err)
	engine, err := os.ReadFile(enginePath)
	suite.Require().NoError(err)
	defer func() {
		suite.NoError(os.WriteFile(topologyPath, topology, 0o644))
		suite.NoError(os.WriteFile(enginePath, engine, 0o644))
		suite.NoError(os.RemoveAll(filepath.Join(dir, "internal/framework/messaging/consumers")))
	}()

	// an event of this app, and one of another
	res := suite.shipwaveCli(dir, "make", "consumer", "SendWelcomeEmail", "--event", "users.activated")
	suite.Require().Zero(res.code, res.out)
	own := consumerSteps(res.out)
	suite.Require().Empty(own.exchange, res.out)
	res = suite.shipwaveCli(dir, "make", "consumer", "ChargeOrder", "--event", "orders.paid", "--from", "billing")
	suite.Require().Zero(res.code, res.out)
	other := consumerSteps(res.out)
	suite.Require().Equal([]string{`const BillingEvents = "billing.events"`}, other.exchange, res.out)

	suite.applyConsumerSteps(dir, own, other)

	for _, args := range [][]string{
		{"build", "./..."},
		{"vet", "./..."},
		{"test", "-count=1", "./internal/framework/..."},
	} {
		res := suite.goTool(dir, args...)
		suite.Zero(res.code, "go %s:\n%s", strings.Join(args, " "), res.out)
	}
}

// steps are the lines "make consumer" prints to paste: the exchange to
// declare (for an event of another app), the queue, the line that registers
// the consumer and the import it needs.
type steps struct {
	exchange, queue, register, imports []string
}

// consumerSteps reads the steps from the output of "make consumer".
func consumerSteps(out string) steps {
	var s steps
	var section *[]string
	for line := range strings.SplitSeq(out, "\n") {
		switch {
		case strings.Contains(line, "declare the exchange"):
			section = &s.exchange
		case strings.Contains(line, "declare its queue"):
			section = &s.queue
		case strings.Contains(line, "register the consumer in registerConsumers"):
			section = &s.register
		case strings.Contains(line, "with the import:"):
			section = &s.imports
		case section != nil && strings.HasPrefix(line, "\t\t"):
			*section = append(*section, strings.TrimPrefix(line, "\t\t"))
		default:
			section = nil
		}
	}
	return s
}

// applyConsumerSteps declares the exchanges and queues of the consumers in
// the topology, and registers them in the engine, as a user would paste the
// lines "make consumer" prints. The caller restores the files.
func (suite *e2eTestSuite) applyConsumerSteps(dir string, consumers ...steps) {
	topologyPath := filepath.Join(dir, "internal/framework/messaging/topology.go")
	enginePath := filepath.Join(dir, "internal/framework/engine/engine.go")
	topology, err := os.ReadFile(topologyPath)
	suite.Require().NoError(err)
	engine, err := os.ReadFile(enginePath)
	suite.Require().NoError(err)

	exchanges, queues := []string{"EventsExchange"}, []string{}
	var declarations, registers []string
	for _, c := range consumers {
		suite.Require().Len(c.queue, 5)
		suite.Require().Len(c.register, 1)
		suite.Require().Len(c.imports, 1)
		for _, exchange := range c.exchange {
			declarations = append(declarations, exchange)
			exchanges = append(exchanges, strings.Fields(exchange)[1])
		}
		declarations = append(declarations, strings.Join(c.queue, "\n"))
		queues = append(queues, strings.Fields(c.queue[0])[1])
		registers = append(registers, c.register[0])
	}

	patched := strings.Replace(string(topology), "import (\n", "import (\n\t\"time\"\n", 1)
	patched = strings.Replace(patched, "var exchanges = []string{EventsExchange}",
		strings.Join(declarations, "\n\n")+"\n\nvar exchanges = []string{"+strings.Join(exchanges, ", ")+"}", 1)
	patched = strings.Replace(patched, "var queues = []amqpx.Queue{}", "var queues = []amqpx.Queue{"+strings.Join(queues, ", ")+"}", 1)
	suite.Require().NotContains(patched, "var queues = []amqpx.Queue{}")
	suite.Require().NoError(os.WriteFile(topologyPath, []byte(patched), 0o644))
	// the consumers share their import
	patched = strings.Replace(string(engine), "import (\n", "import (\n\t"+consumers[0].imports[0]+"\n", 1)
	patched = strings.Replace(patched, "func (app *App) registerConsumers() {\n",
		"func (app *App) registerConsumers() {\n\t"+strings.Join(registers, "\n\t")+"\n", 1)
	suite.Require().NoError(os.WriteFile(enginePath, []byte(patched), 0o644))
}

// billingLiveTest runs in mbilling, which consumes the orders.paid events of
// mshop with a consumer created by "make consumer --from mshop".
// TestBillingTopologyLive: mbilling starts before mshop ever ran, declaring
// mshop's exchange and its own queue bound to it. TestChargeOrderLive: once
// mshop published, mbilling, back up, processes each event once.
const billingLiveTest = `package engine

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tiagocosta/shipwave/pkg/amqpx"
	"mbilling/internal/framework/config"
	"mbilling/internal/framework/messaging"
)

func TestBillingTopologyLive(t *testing.T) {
	cfg, err := config.Load(filepath.Join("..", "..", "..", ".env"))
	require.NoError(t, err)
	app, err := New(cfg)
	require.NoError(t, err)
	require.NotNil(t, app.Broker, "RABBITMQ_URL is set")

	// a failed passive declaration closes its channel: one channel per try
	require.Eventually(t, func() bool {
		ch, err := app.Broker.Channel()
		if err != nil {
			return false
		}
		defer ch.Close()
		_, err = ch.QueueDeclarePassive(messaging.ChargeOrderQueue.Name, true, false, false, false, nil)
		return err == nil
	}, 10*time.Second, 50*time.Millisecond, "the topology is declared on connecting")
	ch, err := app.Broker.Channel()
	require.NoError(t, err)
	require.NoError(t, ch.ExchangeDeclarePassive("mshop.events", "topic", true, false, false, false, nil))
	require.NoError(t, ch.Close())
	// RABBITMQ_QUEUE_TYPE=quorum: a classic declaration of its dead letter
	// queue fails
	require.Equal(t, amqpx.Quorum, cfg.RabbitMQ.QueueType)
	ch, err = app.Broker.Channel()
	require.NoError(t, err)
	_, err = ch.QueueDeclare(amqpx.DeadLetterQueue(messaging.ChargeOrderQueue.Name), true, false, false, false, nil)
	require.ErrorContains(t, err, "inequivalent arg 'x-queue-type'")

	app.Shutdown(context.Background())
}

func TestChargeOrderLive(t *testing.T) {
	cfg, err := config.Load(filepath.Join("..", "..", "..", ".env"))
	require.NoError(t, err)
	app, err := New(cfg)
	require.NoError(t, err)
	require.NotNil(t, app.Consumers, "RABBITMQ_URL is set")
	served := make(chan error, 1)
	go func() { served <- app.Consumers.Serve() }()

	require.Eventually(t, func() bool {
		var processed int
		require.NoError(t, app.DB.Pool.QueryRow("SELECT count(*) FROM inbox WHERE consumer = 'mbilling.charge-order'").Scan(&processed))
		return processed == 2
	}, 15*time.Second, 50*time.Millisecond, "the two events mshop published while mbilling was down")

	ch, err := app.Broker.Channel()
	require.NoError(t, err)
	_, dead, err := ch.Get(amqpx.DeadLetterQueue(messaging.ChargeOrderQueue.Name), true)
	require.NoError(t, err)
	require.False(t, dead, "the consumer rejects a message it cannot decode, or not from mshop")
	require.NoError(t, ch.Close())

	app.Shutdown(context.Background())
	require.NoError(t, <-served)
}
`

// billingProject creates, once, mbilling: a messaging project that consumes
// the events of mshop.
func (suite *e2eTestSuite) billingProject() string {
	dir := filepath.Join(suite.workDir, "mbilling")
	if _, err := os.Stat(dir); err == nil {
		return dir
	}
	res := suite.shipwaveCli(suite.workDir, "new", "mbilling", "--with-messaging", "--shipwave-path", suite.shipwaveDir)
	suite.Require().Zero(res.code, res.out)
	return dir
}

// withChargeOrder gives mbilling, until the test ends, a consumer of mshop's
// orders.paid made by "make consumer --from mshop" and the lines it prints,
// completed as a user would: it decodes the order id from its own copy of the
// contract, and rejects a message without it or not from mshop.
func (suite *e2eTestSuite) withChargeOrder(dir string) {
	topologyPath := filepath.Join(dir, "internal/framework/messaging/topology.go")
	enginePath := filepath.Join(dir, "internal/framework/engine/engine.go")
	topology, err := os.ReadFile(topologyPath)
	suite.Require().NoError(err)
	engine, err := os.ReadFile(enginePath)
	suite.Require().NoError(err)
	testFile := filepath.Join(dir, "internal/framework/engine/billing_live_test.go")
	suite.T().Cleanup(func() {
		_ = os.WriteFile(topologyPath, topology, 0o644)
		_ = os.WriteFile(enginePath, engine, 0o644)
		_ = os.RemoveAll(filepath.Join(dir, "internal/framework/messaging/consumers"))
		_ = os.Remove(testFile)
	})

	res := suite.shipwaveCli(dir, "make", "consumer", "ChargeOrder", "--event", "orders.paid", "--from", "mshop")
	suite.Require().Zero(res.code, res.out)
	steps := consumerSteps(res.out)
	suite.Require().Equal([]string{`const MshopEvents = "mshop.events"`}, steps.exchange, res.out)
	suite.applyConsumerSteps(dir, steps)

	consumerPath := filepath.Join(dir, "internal/framework/messaging/consumers/charge_order.go")
	consumer, err := os.ReadFile(consumerPath)
	suite.Require().NoError(err)
	patched := strings.Replace(string(consumer), "ID uint `json:\"id\"`", "OrderID uint `json:\"order_id\"`", 1)
	patched = strings.Replace(patched, "\t// return c.usecase.Execute(ctx, msg.ID)\n\treturn nil",
		"\tif d.AppId != \"mshop\" || msg.OrderID == 0 {\n\t\treturn amqpx.Permanent(fmt.Errorf(\"unexpected message %s from %q\", d.Body, d.AppId))\n\t}\n\treturn nil", 1)
	suite.Require().Contains(patched, "msg.OrderID == 0")
	suite.Require().NoError(os.WriteFile(consumerPath, []byte(patched), 0o644))
	suite.Require().NoError(os.WriteFile(testFile, []byte(billingLiveTest), 0o644))

	res = suite.goTool(dir, "vet", "./...")
	suite.Require().Zero(res.code, res.out)
}

// TestBetweenAppsLive: mbilling consumes the events of mshop, each app with
// its own database, through the same RabbitMQ, its queues quorum. mbilling starts first and
// stops; mshop publishes (liveTest's TestMessagingLive, which declares its
// exchange as mbilling did); mbilling, back up, processes what mshop
// published while it was down.
func (suite *e2eTestSuite) TestBetweenAppsLive() {
	testcontainers.SkipIfProviderIsNotHealthy(suite.T())
	shop, _ := suite.messagingProjects()
	billing := suite.billingProject()
	env := suite.liveServices("mshop", "mbilling")

	for _, dir := range []string{shop, billing} {
		res := suite.execEnv(dir, env(filepath.Base(dir)), suite.cli, "migrate", "up")
		suite.Require().Zero(res.code, res.out)
	}
	suite.withLiveTest(shop)
	suite.withChargeOrder(billing)

	// mbilling's queues are quorum (RABBITMQ_QUEUE_TYPE), those of mshop
	// classic: the retries and the dead letter queue work the same
	runEnv := func(dir string) []string {
		if dir == billing {
			return append(env(filepath.Base(dir)), "RABBITMQ_QUEUE_TYPE=quorum")
		}
		return env(filepath.Base(dir))
	}
	for _, run := range []struct{ dir, test string }{
		{billing, "TestBillingTopologyLive"},
		{shop, "TestMessagingLive"},
		{billing, "TestChargeOrderLive"},
	} {
		res := suite.execEnv(run.dir, runEnv(run.dir), suite.realGo, "test", "-count=1", "-run", "^"+run.test+"$", "-v", "./internal/framework/engine/")
		suite.Require().Contains(res.out, "--- PASS: "+run.test, res.out)
		suite.Require().Zero(res.code, res.out)
	}
}
