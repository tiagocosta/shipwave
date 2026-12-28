package amqpx

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/suite"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/rabbitmq"
	"github.com/tiagocosta/shipwave/pkg/logtest"
)

// brokerTestSuite runs the Conn against a real RabbitMQ, in a container
// (testcontainers). It is skipped when Docker is not available.
type brokerTestSuite struct {
	suite.Suite
	container *rabbitmq.RabbitMQContainer
	url       string
}

func TestBrokerTestSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a RabbitMQ container")
	}
	suite.Run(t, new(brokerTestSuite))
}

func (suite *brokerTestSuite) SetupSuite() {
	testcontainers.SkipIfProviderIsNotHealthy(suite.T())
	ctx := context.Background()

	container, err := rabbitmq.Run(ctx, "rabbitmq:4-alpine")
	testcontainers.CleanupContainer(suite.T(), container)
	suite.Require().NoError(err)
	suite.container = container

	suite.url, err = container.AmqpURL(ctx)
	suite.Require().NoError(err)
}

// name is a name of the broker unique to the test.
func (suite *brokerTestSuite) name(suffix string) string {
	parts := strings.Split(suite.T().Name(), "/")
	return parts[len(parts)-1] + "." + suffix
}

// adminChannel opens a channel on a plain connection of its own, to inspect
// the broker: closeAllConnections does not leave it broken for later calls.
func (suite *brokerTestSuite) adminChannel() *amqp.Channel {
	ch, err := suite.openAdminChannel()
	suite.Require().NoError(err)
	return ch
}

func (suite *brokerTestSuite) openAdminChannel() (*amqp.Channel, error) {
	conn, err := amqp.Dial(suite.url)
	if err != nil {
		return nil, err
	}
	suite.T().Cleanup(func() { _ = conn.Close() })
	return conn.Channel()
}

// exists tells whether the queue exists, with a passive declaration (which
// closes the channel when it does not).
func (suite *brokerTestSuite) exists(queue string) bool {
	ch, err := suite.openAdminChannel()
	if err != nil {
		return false
	}
	_, err = ch.QueueDeclarePassive(queue, true, false, false, false, nil)
	return err == nil
}

// get takes the next message of queue, waiting up to wait for one.
func (suite *brokerTestSuite) get(queue string, wait time.Duration) (amqp.Delivery, bool) {
	ch := suite.adminChannel()
	deadline := time.Now().Add(wait)
	for {
		msg, ok, err := ch.Get(queue, true)
		suite.Require().NoError(err)
		if ok || time.Now().After(deadline) {
			return msg, ok
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (suite *brokerTestSuite) dial(opts ...Option) *Conn {
	opts = append([]Option{WithBackoff(50*time.Millisecond, 200*time.Millisecond), WithLog(slog.New(slog.DiscardHandler))}, opts...)
	c, err := Dial(suite.url, opts...)
	suite.Require().NoError(err)
	suite.T().Cleanup(func() { _ = c.Close() })
	return c
}

// withJitter sets the wait before a reconnection attempt, from its delay.
func withJitter(jitter func(time.Duration) time.Duration) Option {
	return func(o *options) { o.jitter = jitter }
}

// declareExchange is a Setup that declares a durable topic exchange.
func declareExchange(name string) Setup {
	return func(ch *amqp.Channel) error {
		return ch.ExchangeDeclare(name, amqp.ExchangeTopic, true, false, false, false, nil)
	}
}

// closeAllConnections makes the broker drop every client connection, as when
// it restarts or the network fails.
func (suite *brokerTestSuite) closeAllConnections() {
	code, out, err := suite.container.Exec(context.Background(),
		[]string{"rabbitmqctl", "close_all_connections", "test"})
	suite.Require().NoError(err)
	output, _ := io.ReadAll(out)
	suite.Require().Equal(0, code, string(output))
}

func (suite *brokerTestSuite) Test_GivenSetups_WhenDial_ThenTheyRunInOrderAndTheConnIsUp() {
	exchange, queue := suite.name("events"), suite.name("queue")

	c := suite.dial(
		WithSetup(declareExchange(exchange)),
		WithSetup(func(ch *amqp.Channel) error {
			return DeclareQueue(ch, Queue{Name: queue, Bindings: []Binding{{Exchange: exchange, Key: "#"}}})
		}),
	)

	suite.True(c.Connected())
	suite.NoError(c.Ping(context.Background()))
	suite.True(suite.exists(queue), "the second setup binds to the exchange of the first")
}

func (suite *brokerTestSuite) Test_GivenAFailingSetup_WhenDial_ThenFailsWithoutLeavingAConnection() {
	_, err := Dial(suite.url, WithSetup(func(ch *amqp.Channel) error {
		// binding to an exchange that does not exist
		return DeclareQueue(ch, Queue{Name: suite.name("queue"), Bindings: []Binding{{Exchange: suite.name("missing"), Key: "#"}}})
	}))

	suite.ErrorContains(err, "amqpx: setup 0")
	suite.ErrorContains(err, "NOT_FOUND")
}

func (suite *brokerTestSuite) Test_GivenABoundQueue_WhenPublishConfirmed_ThenTheMessageIsDeliveredPersistent() {
	exchange, queue := suite.name("events"), suite.name("queue")
	c := suite.dial(WithSetup(declareExchange(exchange)), WithSetup(func(ch *amqp.Channel) error {
		return DeclareQueue(ch, Queue{Name: queue, Bindings: []Binding{{Exchange: exchange, Key: "users.*"}}})
	}))

	err := c.PublishConfirmed(context.Background(), exchange, "users.activated", amqp.Publishing{
		MessageId: "m-1", ContentType: "application/json", Body: []byte(`{"user_id":7}`),
	})

	suite.Require().NoError(err)
	msg, ok := suite.get(queue, time.Second)
	suite.Require().True(ok)
	suite.Equal("m-1", msg.MessageId)
	suite.Equal("users.activated", msg.RoutingKey)
	suite.Equal("application/json", msg.ContentType)
	suite.Equal(`{"user_id":7}`, string(msg.Body))
	suite.Equal(amqp.Persistent, msg.DeliveryMode, "survives a broker restart")
}

func (suite *brokerTestSuite) Test_GivenATransientMessage_WhenPublishConfirmed_ThenItsDeliveryModeIsKept() {
	queue := suite.name("queue")
	c := suite.dial(WithSetup(func(ch *amqp.Channel) error { return DeclareQueue(ch, Queue{Name: queue}) }))

	suite.Require().NoError(c.PublishConfirmed(context.Background(), "", queue, amqp.Publishing{DeliveryMode: amqp.Transient}))

	msg, ok := suite.get(queue, time.Second)
	suite.Require().True(ok)
	suite.Equal(amqp.Transient, msg.DeliveryMode)
}

func (suite *brokerTestSuite) Test_GivenNoBoundQueue_WhenPublishConfirmed_ThenItIsConfirmedAndDropped() {
	exchange := suite.name("events")
	c := suite.dial(WithSetup(declareExchange(exchange)))

	suite.NoError(c.PublishConfirmed(context.Background(), exchange, "nobody.listens", amqp.Publishing{}))
}

func (suite *brokerTestSuite) Test_GivenAMissingExchange_WhenPublishConfirmed_ThenErrNotConfirmedAndTheNextPublishWorks() {
	exchange, queue := suite.name("events"), suite.name("queue")
	c := suite.dial(WithSetup(declareExchange(exchange)), WithSetup(func(ch *amqp.Channel) error {
		return DeclareQueue(ch, Queue{Name: queue, Bindings: []Binding{{Exchange: exchange, Key: "#"}}})
	}))

	err := c.PublishConfirmed(context.Background(), suite.name("missing"), "k", amqp.Publishing{})

	suite.ErrorIs(err, ErrNotConfirmed)
	suite.ErrorContains(err, "NOT_FOUND", "the reason the broker gave")
	suite.True(c.Connected(), "the broker closes the channel, not the connection")

	suite.Require().NoError(c.PublishConfirmed(context.Background(), exchange, "k", amqp.Publishing{Body: []byte("after")}))
	msg, ok := suite.get(queue, time.Second)
	suite.Require().True(ok)
	suite.Equal("after", string(msg.Body))
}

func (suite *brokerTestSuite) Test_GivenACanceledContext_WhenPublishConfirmed_ThenItsError() {
	queue := suite.name("queue")
	c := suite.dial(WithSetup(func(ch *amqp.Channel) error { return DeclareQueue(ch, Queue{Name: queue}) }))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	suite.ErrorIs(c.PublishConfirmed(ctx, "", queue, amqp.Publishing{}), context.Canceled)
}

func (suite *brokerTestSuite) Test_GivenTheConnectionDrops_WhenTheBrokerIsBack_ThenItReconnectsAndRunsTheSetupsAgain() {
	exchange, queue := suite.name("events"), suite.name("queue")
	log, logs := logtest.New()
	c := suite.dial(WithLog(log), WithName(suite.name("conn")),
		WithSetup(declareExchange(exchange)),
		WithSetup(func(ch *amqp.Channel) error {
			return DeclareQueue(ch, Queue{Name: queue, Bindings: []Binding{{Exchange: exchange, Key: "#"}}})
		}))
	// what the setups declared is gone, as after a broker restart without durable data
	_, err := suite.adminChannel().QueueDelete(queue, false, false, false)
	suite.Require().NoError(err)

	suite.closeAllConnections()

	suite.Eventually(func() bool { return c.Connected() && suite.exists(queue) }, 10*time.Second, 50*time.Millisecond,
		"reconnected, with the queue declared again")
	lost, ok := logs.Find("amqpx connection lost")
	suite.Require().True(ok)
	suite.Equal(slog.LevelWarn, lost.Level)
	suite.Contains(lost.Attrs["reason"], "CONNECTION_FORCED", "the reason the broker gave")
	reconnected, ok := logs.Find("amqpx reconnected")
	suite.Require().True(ok)
	suite.Equal(slog.LevelInfo, reconnected.Level)

	suite.Require().NoError(c.PublishConfirmed(context.Background(), exchange, "k", amqp.Publishing{Body: []byte("again")}),
		"the publish channel is opened again on the new connection")
	msg, ok := suite.get(queue, time.Second)
	suite.Require().True(ok)
	suite.Equal("again", string(msg.Body))
}

func (suite *brokerTestSuite) Test_GivenAChannel_WhenTheConnectionDrops_ThenTheChannelClosesAndANewOneOpensAfterReconnecting() {
	c := suite.dial()
	ch, err := c.Channel()
	suite.Require().NoError(err)

	suite.closeAllConnections()

	suite.Eventually(ch.IsClosed, 5*time.Second, 20*time.Millisecond)
	suite.Eventually(c.Connected, 10*time.Second, 50*time.Millisecond)
	again, err := c.Channel()
	suite.Require().NoError(err)
	suite.False(again.IsClosed())
}

func (suite *brokerTestSuite) Test_GivenAConn_WhenClosed_ThenItStopsAndDoesNotReconnect() {
	c := suite.dial()

	suite.Require().NoError(c.Close())

	suite.False(c.Connected())
	suite.ErrorIs(c.PublishConfirmed(context.Background(), "", "q", amqp.Publishing{}), ErrClosed)
	suite.NoError(c.Close())
}

func (suite *brokerTestSuite) Test_GivenAFailingReconnection_WhenClosed_ThenItStopsTrying() {
	queue := suite.name("queue")
	var fail atomic.Bool
	log, logs := logtest.New()
	c := suite.dial(WithLog(log), WithSetup(func(ch *amqp.Channel) error {
		if fail.Load() {
			// a binding to an exchange that does not exist fails the setup
			return DeclareQueue(ch, Queue{Name: queue, Bindings: []Binding{{Exchange: "missing-" + queue, Key: "#"}}})
		}
		return nil
	}))
	fail.Store(true)

	suite.closeAllConnections()
	suite.Eventually(func() bool { return logs.Count("amqpx reconnect failed") > 0 }, 10*time.Second, 20*time.Millisecond)
	failed, _ := logs.Find("amqpx reconnect failed")
	suite.Equal(slog.LevelWarn, failed.Level)
	suite.Equal(100*time.Millisecond, failed.Attrs["retry_in"], "the delay of the next attempt, doubled from the first")
	suite.Contains(fmt.Sprint(failed.Attrs["error"]), "missing-"+queue)

	done := make(chan error, 1)
	go func() { done <- c.Close() }()
	select {
	case err := <-done:
		suite.NoError(err)
	case <-time.After(5 * time.Second):
		suite.Fail("Close did not stop the reconnection")
	}
	suite.False(c.Connected())
}

// Test_GivenALostConnectionNotYetSeenByTheWatcher_WhenUsed_ThenItIsDown covers the
// moment between the broker closing the connection and the watcher clearing it.
func (suite *brokerTestSuite) Test_GivenALostConnectionNotYetSeenByTheWatcher_WhenUsed_ThenItIsDown() {
	lost, err := amqp.Dial(suite.url)
	suite.Require().NoError(err)
	suite.Require().NoError(lost.Close())
	c := &Conn{conn: lost, done: make(chan struct{})}

	suite.False(c.Connected())
	suite.ErrorIs(c.Ping(context.Background()), ErrNotConnected)
	_, err = c.Channel()
	suite.ErrorIs(err, ErrNotConnected)
	suite.NoError(c.Close(), "a connection that is already closed is not an error")
}

func (suite *brokerTestSuite) Test_GivenAQueueWithRetries_WhenDeclared_ThenAMessageInARetryQueueGoesBackAfterItsDelay() {
	exchange, queue := suite.name("events"), suite.name("queue")
	q := Queue{Name: queue, Bindings: []Binding{{Exchange: exchange, Key: "orders.*"}}, Retry: []time.Duration{200 * time.Millisecond, time.Minute}}
	ch := suite.adminChannel()
	suite.Require().NoError(declareExchange(exchange)(ch))

	suite.Require().NoError(DeclareQueue(ch, q))
	suite.Require().NoError(DeclareQueue(ch, q), "idempotent: a reconnection declares it again")

	for _, name := range []string{queue, DeadLetterQueue(queue), RetryQueue(queue, 200*time.Millisecond), RetryQueue(queue, time.Minute)} {
		suite.True(suite.exists(name), name)
	}

	// what a consumer does with a failed message: send it to a retry queue
	suite.Require().NoError(ch.PublishWithContext(context.Background(), "", RetryQueue(queue, 200*time.Millisecond), false, false,
		amqp.Publishing{MessageId: "m-1"}))
	_, ok := suite.get(queue, 50*time.Millisecond)
	suite.False(ok, "it waits its delay first")
	msg, ok := suite.get(queue, 3*time.Second)
	suite.Require().True(ok, "back in the queue after the delay")
	suite.Equal("m-1", msg.MessageId)

	// and the bindings route the exchange's messages to the queue
	suite.Require().NoError(ch.PublishWithContext(context.Background(), exchange, "orders.paid", false, false, amqp.Publishing{MessageId: "m-2"}))
	msg, ok = suite.get(queue, time.Second)
	suite.Require().True(ok)
	suite.Equal("m-2", msg.MessageId)
}

func (suite *brokerTestSuite) Test_GivenAnInvalidQueue_WhenDeclared_ThenNothingIsDeclared() {
	queue := suite.name("queue")

	err := DeclareQueue(suite.adminChannel(), Queue{Name: queue, Retry: []time.Duration{0}})

	suite.ErrorIs(err, ErrInvalidQueue)
	suite.False(suite.exists(queue))
}

func (suite *brokerTestSuite) Test_GivenAQuorumQueue_WhenDeclared_ThenItIsQuorumAndRetriesAndDeadLetters() {
	queue := suite.name("queue")
	c := suite.dial()
	q := Queue{Name: queue, Retry: []time.Duration{100 * time.Millisecond}, Type: Quorum}

	suite.declare(c, q)

	// a classic declaration of the queues fails: they are quorum
	_, err := suite.adminChannel().QueueDeclare(DeadLetterQueue(queue), true, false, false, false, nil)
	suite.ErrorContains(err, "inequivalent arg 'x-queue-type'")
	_, err = suite.adminChannel().QueueDeclare(queue, true, false, false, false,
		amqp.Table{"x-dead-letter-exchange": "", "x-dead-letter-routing-key": DeadLetterQueue(queue)})
	suite.ErrorContains(err, "inequivalent arg 'x-queue-type'")
	// a message in its retry queue comes back after the delay
	suite.send(c, RetryQueue(queue, 100*time.Millisecond), amqp.Publishing{Body: []byte("retried")})
	msg, ok := suite.get(queue, 5*time.Second)
	suite.Require().True(ok, "back from the retry queue")
	suite.Equal("retried", string(msg.Body))
	// a message the broker dead-letters, as past the delivery limit, goes to
	// the dead letter queue
	suite.send(c, queue, amqp.Publishing{Body: []byte("poison")})
	ch := suite.adminChannel()
	delivery, ok, err := ch.Get(queue, false)
	suite.Require().NoError(err)
	suite.Require().True(ok)
	suite.Require().NoError(delivery.Reject(false))
	dead, ok := suite.get(DeadLetterQueue(queue), 5*time.Second)
	suite.Require().True(ok, "in the dead letter queue")
	suite.Equal("poison", string(dead.Body))
}
